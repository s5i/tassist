package cam

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dgraph-io/badger/v4"
)

const (
	keyCamPrefix       = "cam/"
	keyFilePrefix      = "file/" // basename -> hash
	keyMonsterPrefix   = "idx/monster/"
	keyNPCPrefix       = "idx/npc/"
	keyPlayerPrefix    = "idx/player/"
	keyNameMonsterPref = "name/monster/"
	keyNameNPCPref     = "name/npc/"
	keyNamePlayerPref  = "name/player/"
)

// Index is a BadgerDB-backed CAM summary store.
type Index struct {
	db *badger.DB
}

// OpenIndex opens (or creates) a BadgerDB at dir.
func OpenIndex(dir string) (*Index, error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	opts := badger.DefaultOptions(dir).WithLogger(nil).WithValueLogFileSize(1 << 24)
	db, err := badger.Open(opts)
	if err != nil {
		return nil, err
	}
	return &Index{db: db}, nil
}

func (idx *Index) Close() error {
	if idx == nil || idx.db == nil {
		return nil
	}
	return idx.db.Close()
}

func camKey(hash string) []byte {
	return []byte(keyCamPrefix + hash)
}

func fileKey(basename string) []byte {
	return []byte(keyFilePrefix + basename)
}

func idxKey(prefix, name, hash string) []byte {
	return []byte(prefix + strings.ToLower(name) + "/" + hash)
}

func nameKey(prefix, name string) []byte {
	return []byte(prefix + strings.ToLower(name))
}

// Put stores (or replaces) a Record and its secondary indexes.
func (idx *Index) Put(rec *Record) error {
	return idx.db.Update(func(txn *badger.Txn) error {
		if old, err := idx.getInTxn(txn, rec.Hash); err == nil && old != nil {
			if err := idx.dropIndexes(txn, old); err != nil {
				return err
			}
			if old.Basename != "" && old.Basename != rec.Basename {
				if err := txn.Delete(fileKey(old.Basename)); err != nil && err != badger.ErrKeyNotFound {
					return err
				}
			}
		} else if err != nil && err != badger.ErrKeyNotFound {
			return err
		}

		// Same basename with a different hash: drop the previous record.
		if rec.Basename != "" {
			if item, err := txn.Get(fileKey(rec.Basename)); err == nil {
				var prevHash string
				if err := item.Value(func(v []byte) error {
					prevHash = string(v)
					return nil
				}); err != nil {
					return err
				}
				if prevHash != "" && prevHash != rec.Hash {
					if prev, err := idx.getInTxn(txn, prevHash); err == nil && prev != nil {
						if err := idx.dropIndexes(txn, prev); err != nil {
							return err
						}
					} else if err != nil && err != badger.ErrKeyNotFound {
						return err
					}
					if err := txn.Delete(camKey(prevHash)); err != nil && err != badger.ErrKeyNotFound {
						return err
					}
				}
			} else if err != badger.ErrKeyNotFound {
				return err
			}
		}

		raw, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		if err := txn.Set(camKey(rec.Hash), raw); err != nil {
			return err
		}
		if rec.Basename != "" {
			if err := txn.Set(fileKey(rec.Basename), []byte(rec.Hash)); err != nil {
				return err
			}
		}
		return idx.writeIndexes(txn, rec)
	})
}

// Delete removes a Record and its secondary indexes.
func (idx *Index) Delete(hash string) error {
	return idx.db.Update(func(txn *badger.Txn) error {
		old, err := idx.getInTxn(txn, hash)
		if err == badger.ErrKeyNotFound {
			return nil
		}
		if err != nil {
			return err
		}
		if err := idx.dropIndexes(txn, old); err != nil {
			return err
		}
		if old.Basename != "" {
			if item, err := txn.Get(fileKey(old.Basename)); err == nil {
				var mapped string
				_ = item.Value(func(v []byte) error {
					mapped = string(v)
					return nil
				})
				if mapped == hash {
					if err := txn.Delete(fileKey(old.Basename)); err != nil && err != badger.ErrKeyNotFound {
						return err
					}
				}
			} else if err != badger.ErrKeyNotFound {
				return err
			}
		}
		return txn.Delete(camKey(hash))
	})
}

// Get returns a Record by hash.
func (idx *Index) Get(hash string) (*Record, error) {
	var rec *Record
	err := idx.db.View(func(txn *badger.Txn) error {
		var err error
		rec, err = idx.getInTxn(txn, hash)
		return err
	})
	if err == badger.ErrKeyNotFound {
		return nil, nil
	}
	return rec, err
}

// Has reports whether hash is already indexed.
func (idx *Index) Has(hash string) (bool, error) {
	err := idx.db.View(func(txn *badger.Txn) error {
		_, err := txn.Get(camKey(hash))
		return err
	})
	if err == badger.ErrKeyNotFound {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// HasBasename reports whether a CAM basename has already been indexed.
func (idx *Index) HasBasename(basename string) (bool, error) {
	if basename == "" {
		return false, nil
	}
	err := idx.db.View(func(txn *badger.Txn) error {
		_, err := txn.Get(fileKey(basename))
		return err
	})
	if err == badger.ErrKeyNotFound {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// AllHashes returns every indexed CAM hash.
func (idx *Index) AllHashes() ([]string, error) {
	var out []string
	err := idx.db.View(func(txn *badger.Txn) error {
		it := txn.NewIterator(badger.DefaultIteratorOptions)
		defer it.Close()
		prefix := []byte(keyCamPrefix)
		for it.Seek(prefix); it.ValidForPrefix(prefix); it.Next() {
			k := it.Item().Key()
			out = append(out, string(k[len(prefix):]))
		}
		return nil
	})
	return out, err
}

// Search finds cams that contain all requested monsters, NPCs, and players (AND within each criterion).
func (idx *Index) Search(monsters, npcs, players []string) ([]*Record, error) {
	sets := make([]map[string]struct{}, 0, len(monsters)+len(npcs)+len(players))
	for _, n := range monsters {
		s, err := idx.hashesFor(keyMonsterPrefix, n)
		if err != nil {
			return nil, err
		}
		sets = append(sets, s)
	}
	for _, n := range npcs {
		s, err := idx.hashesFor(keyNPCPrefix, n)
		if err != nil {
			return nil, err
		}
		sets = append(sets, s)
	}
	for _, n := range players {
		s, err := idx.hashesFor(keyPlayerPrefix, n)
		if err != nil {
			return nil, err
		}
		sets = append(sets, s)
	}

	var hashes map[string]struct{}
	if len(sets) == 0 {
		// No filters: return all.
		all, err := idx.AllHashes()
		if err != nil {
			return nil, err
		}
		hashes = make(map[string]struct{}, len(all))
		for _, h := range all {
			hashes[h] = struct{}{}
		}
	} else {
		hashes = sets[0]
		for _, s := range sets[1:] {
			hashes = intersect(hashes, s)
		}
	}

	out := make([]*Record, 0, len(hashes))
	for h := range hashes {
		rec, err := idx.Get(h)
		if err != nil {
			return nil, err
		}
		if rec != nil {
			out = append(out, rec)
		}
	}
	slices.SortFunc(out, func(a, b *Record) int {
		return strings.Compare(strings.ToLower(a.Basename), strings.ToLower(b.Basename))
	})
	return out, nil
}

// Autocomplete returns names for kind ("monster","npc","player") matching prefix (case-insensitive).
func (idx *Index) Autocomplete(kind, prefix string, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 20
	}
	var pref string
	switch kind {
	case "monster", "monsters":
		pref = keyNameMonsterPref
	case "npc", "npcs":
		pref = keyNameNPCPref
	case "player", "players":
		pref = keyNamePlayerPref
	default:
		return nil, fmt.Errorf("unknown kind %q", kind)
	}

	needle := strings.ToLower(prefix)
	seek := []byte(pref + needle)
	var out []string
	display := map[string]string{}

	err := idx.db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.PrefetchValues = true
		it := txn.NewIterator(opts)
		defer it.Close()
		for it.Seek(seek); it.ValidForPrefix([]byte(pref)); it.Next() {
			item := it.Item()
			key := string(item.Key())
			nameLower := key[len(pref):]
			if needle != "" && !strings.HasPrefix(nameLower, needle) {
				// Past the matching prefix range.
				if nameLower > needle && !strings.HasPrefix(nameLower, needle) {
					break
				}
				continue
			}
			var canon string
			if err := item.Value(func(v []byte) error {
				canon = string(v)
				return nil
			}); err != nil {
				return err
			}
			if canon == "" {
				canon = nameLower
			}
			if _, ok := display[nameLower]; !ok {
				display[nameLower] = canon
				out = append(out, canon)
				if len(out) >= limit {
					return nil
				}
			}
		}
		return nil
	})
	return out, err
}

func (idx *Index) hashesFor(prefix, name string) (map[string]struct{}, error) {
	out := map[string]struct{}{}
	p := []byte(prefix + strings.ToLower(name) + "/")
	err := idx.db.View(func(txn *badger.Txn) error {
		it := txn.NewIterator(badger.DefaultIteratorOptions)
		defer it.Close()
		for it.Seek(p); it.ValidForPrefix(p); it.Next() {
			k := string(it.Item().Key())
			hash := k[len(p):]
			out[hash] = struct{}{}
		}
		return nil
	})
	return out, err
}

func intersect(a, b map[string]struct{}) map[string]struct{} {
	out := map[string]struct{}{}
	for k := range a {
		if _, ok := b[k]; ok {
			out[k] = struct{}{}
		}
	}
	return out
}

func (idx *Index) getInTxn(txn *badger.Txn, hash string) (*Record, error) {
	item, err := txn.Get(camKey(hash))
	if err != nil {
		return nil, err
	}
	var rec Record
	if err := item.Value(func(v []byte) error {
		return json.Unmarshal(v, &rec)
	}); err != nil {
		return nil, err
	}
	return &rec, nil
}

func (idx *Index) writeIndexes(txn *badger.Txn, rec *Record) error {
	for n := range rec.Monsters {
		if err := txn.Set(idxKey(keyMonsterPrefix, n, rec.Hash), nil); err != nil {
			return err
		}
		if err := txn.Set(nameKey(keyNameMonsterPref, n), []byte(n)); err != nil {
			return err
		}
	}
	for _, n := range rec.NPCs {
		if err := txn.Set(idxKey(keyNPCPrefix, n, rec.Hash), nil); err != nil {
			return err
		}
		if err := txn.Set(nameKey(keyNameNPCPref, n), []byte(n)); err != nil {
			return err
		}
	}
	for _, n := range rec.Players {
		if err := txn.Set(idxKey(keyPlayerPrefix, n, rec.Hash), nil); err != nil {
			return err
		}
		if err := txn.Set(nameKey(keyNamePlayerPref, n), []byte(n)); err != nil {
			return err
		}
	}
	return nil
}

func (idx *Index) dropIndexes(txn *badger.Txn, rec *Record) error {
	for n := range rec.Monsters {
		if err := txn.Delete(idxKey(keyMonsterPrefix, n, rec.Hash)); err != nil && err != badger.ErrKeyNotFound {
			return err
		}
	}
	for _, n := range rec.NPCs {
		if err := txn.Delete(idxKey(keyNPCPrefix, n, rec.Hash)); err != nil && err != badger.ErrKeyNotFound {
			return err
		}
	}
	for _, n := range rec.Players {
		if err := txn.Delete(idxKey(keyPlayerPrefix, n, rec.Hash)); err != nil && err != badger.ErrKeyNotFound {
			return err
		}
	}
	return nil
}

// PathForServer returns the on-disk index directory for a server id.
func PathForServer(dataDir, server string) string {
	return filepath.Join(dataDir, "cam_index", server)
}

// DurationJSON helps encode durations as seconds in API responses.
func DurationSeconds(d time.Duration) int {
	return int(d / time.Second)
}
