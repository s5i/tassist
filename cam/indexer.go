package cam

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/s5i/tcam/dat"
)

const defaultRebuildInterval = 5 * time.Minute

// Indexer scans a CAM directory, maintains a Badger index, and rebuilds periodically.
type Indexer struct {
	dataDir string
	server  string

	mu       sync.Mutex
	index    *Index
	camDir   string
	datPath  string
	datFile  *dat.File
	status   IndexStatus
	interval time.Duration

	kick chan struct{}
}

// NewIndexer creates an Indexer for the given server. Call Configure then Run.
func NewIndexer(dataDir, server string) *Indexer {
	return &Indexer{
		dataDir:  dataDir,
		server:   server,
		interval: defaultRebuildInterval,
		kick:     make(chan struct{}, 1),
	}
}

// Configure updates CAM directory and .dat path. Triggers a rebuild.
func (ix *Indexer) Configure(camDir, datPath string) error {
	ix.mu.Lock()
	defer ix.mu.Unlock()

	changed := ix.camDir != camDir || ix.datPath != datPath
	ix.camDir = camDir
	ix.datPath = datPath

	if ix.index == nil {
		idx, err := OpenIndex(PathForServer(ix.dataDir, ix.server))
		if err != nil {
			return err
		}
		ix.index = idx
	}

	if datPath != "" {
		f, err := os.Open(datPath)
		if err != nil {
			ix.datFile = nil
			ix.status.Error = err.Error()
			return err
		}
		defer f.Close()
		datFile, err := dat.Read(f)
		if err != nil {
			ix.datFile = nil
			ix.status.Error = err.Error()
			return err
		}
		ix.datFile = datFile
		ix.status.Error = ""
	} else {
		ix.datFile = nil
		ix.status.Error = ""
	}

	if changed {
		ix.requestRebuildLocked()
	}
	return nil
}

// Close shuts down the underlying index.
func (ix *Indexer) Close() error {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if ix.index == nil {
		return nil
	}
	err := ix.index.Close()
	ix.index = nil
	return err
}

// Status returns a snapshot of indexing progress.
func (ix *Indexer) Status() IndexStatus {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	st := ix.status
	if st.Indexing {
		st.Remaining = st.Total - st.Done
		st.Message = formatStatus(st.Done, st.Total)
	}
	return st
}

// Index returns the underlying Index (may be nil before Configure).
func (ix *Indexer) Index() *Index {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return ix.index
}

// RequestRebuild asks the indexer to rescan soon.
func (ix *Indexer) RequestRebuild() {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.requestRebuildLocked()
}

func (ix *Indexer) requestRebuildLocked() {
	select {
	case ix.kick <- struct{}{}:
	default:
	}
}

// Run periodically rebuilds the index until ctx is cancelled.
func (ix *Indexer) Run(ctx context.Context) error {
	// Initial rebuild.
	ix.rebuild(ctx)

	ticker := time.NewTicker(ix.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			ix.rebuild(ctx)
		case <-ix.kick:
			ix.rebuild(ctx)
		}
	}
}

func (ix *Indexer) rebuild(ctx context.Context) {
	ix.mu.Lock()
	camDir := ix.camDir
	datFile := ix.datFile
	idx := ix.index
	ix.mu.Unlock()

	if camDir == "" || datFile == nil || idx == nil {
		return
	}

	entries, err := listCamFiles(camDir)
	if err != nil {
		ix.mu.Lock()
		ix.status.Error = err.Error()
		ix.mu.Unlock()
		log.Printf("Cams: list %s: %v", camDir, err)
		return
	}

	ix.mu.Lock()
	ix.status = IndexStatus{Indexing: true, Total: len(entries), Done: 0}
	ix.mu.Unlock()

	seen := map[string]struct{}{}
	var indexed int
	for _, path := range entries {
		if ctx.Err() != nil {
			break
		}

		hash, err := HashFile(path)
		if err != nil {
			log.Printf("Cams: hash %s: %v", path, err)
			ix.bumpDone(len(entries))
			continue
		}
		seen[hash] = struct{}{}

		has, err := idx.Has(hash)
		if err != nil {
			log.Printf("Cams: has %s: %v", hash, err)
			ix.bumpDone(len(entries))
			continue
		}
		if has {
			// Refresh basename in case the file was renamed.
			if rec, err := idx.Get(hash); err == nil && rec != nil {
				base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
				if rec.Basename != base {
					rec.Basename = base
					_ = idx.Put(rec)
				}
			}
			ix.bumpDone(len(entries))
			continue
		}

		rec, err := Analyze(path, datFile)
		if err != nil {
			log.Printf("Cams: analyze %s: %v", path, err)
			ix.bumpDone(len(entries))
			continue
		}
		rec.Basename = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		if err := idx.Put(rec); err != nil {
			log.Printf("Cams: store %s: %v", path, err)
		} else {
			indexed++
		}
		ix.bumpDone(len(entries))
	}

	// Drop records for files that disappeared.
	all, err := idx.AllHashes()
	if err == nil {
		for _, h := range all {
			if _, ok := seen[h]; !ok {
				_ = idx.Delete(h)
			}
		}
	}

	ix.mu.Lock()
	ix.status.Indexing = false
	ix.status.Done = ix.status.Total
	ix.status.Remaining = 0
	ix.status.Message = ""
	ix.mu.Unlock()

	if indexed > 0 {
		log.Printf("Cams: indexed %d new file(s).", indexed)
	}
}

func (ix *Indexer) bumpDone(total int) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.status.Done++
	ix.status.Total = total
	ix.status.Remaining = total - ix.status.Done
}

func formatStatus(done, total int) string {
	remaining := total - done
	if remaining < 0 {
		remaining = 0
	}
	return "Indexing CAM files: " + strconv.Itoa(remaining) + " / " + strconv.Itoa(total) + " remaining…"
}

func listCamFiles(dir string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if strings.EqualFold(filepath.Ext(d.Name()), ".cam") {
			out = append(out, path)
		}
		return nil
	})
	return out, err
}
