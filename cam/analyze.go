package cam

import (
	"crypto/sha256"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tcam "github.com/s5i/tcam/cam"
	"github.com/s5i/tcam/dat"
	"github.com/s5i/tcam/data"
)

// HashFile returns the SHA-256 hex digest of path.
func HashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// Analyze parses a CAM file and returns its indexed Record.
func Analyze(path string, datFile *dat.File) (*Record, error) {
	if datFile == nil {
		return nil, fmt.Errorf("dat file is required")
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	h := sha256.New()
	tee := io.TeeReader(f, h)
	// Read into memory so we can re-seek for parsing after hashing.
	buf, err := io.ReadAll(tee)
	if err != nil {
		return nil, err
	}
	hash := fmt.Sprintf("%x", h.Sum(nil))

	rs := &seekBuffer{b: buf}

	monsters := map[string]map[uint32]struct{}{} // name -> unique creature IDs
	npcs := map[string]struct{}{}
	players := map[string]struct{}{}

	var firstExp, lastExp uint32
	var haveExp bool
	var firstML, lastML byte
	var haveML bool
	var firstSkills, lastSkills [7]data.SkillValue
	var haveSkills bool
	var meta data.CamMetadata

	for op, err := range tcam.Parse(rs, &tcam.ParseOpts{
		DATFile: datFile,
		TFilter: map[data.OpType]bool{
			data.TMap:           true,
			data.TMoveNorth:     true,
			data.TMoveSouth:     true,
			data.TMoveEast:      true,
			data.TMoveWest:      true,
			data.TMoveFloorDown: true,
			data.TMoveFloorUp:   true,
			data.TTileItemAdd:   true,
			data.TTileUpdate:    true,
			data.TPlayerStats:   true,
			data.TPlayerSkills:  true,
			data.TCamMetadata:   true,
		},
	}) {
		if err != nil {
			return nil, err
		}

		switch msg := op.(type) {
		case data.Map:
			collectCreatures(msg.Tiles, monsters, npcs, players)
		case data.MoveNorth:
			collectCreatures(msg.Tiles, monsters, npcs, players)
		case data.MoveSouth:
			collectCreatures(msg.Tiles, monsters, npcs, players)
		case data.MoveEast:
			collectCreatures(msg.Tiles, monsters, npcs, players)
		case data.MoveWest:
			collectCreatures(msg.Tiles, monsters, npcs, players)
		case data.MoveFloorDown:
			collectCreatures(msg.Tiles, monsters, npcs, players)
		case data.MoveFloorUp:
			collectCreatures(msg.Tiles, monsters, npcs, players)
		case data.TileItemAdd:
			collectCreatures([]data.Tile{{Things: []data.Thing{msg.Thing}}}, monsters, npcs, players)
		case data.TileUpdate:
			if msg.HasTile {
				collectCreatures([]data.Tile{msg.Tile}, monsters, npcs, players)
			}
		case data.PlayerStats:
			if !haveExp {
				firstExp, lastExp = msg.Exp, msg.Exp
				firstML, lastML = msg.MagicLvl, msg.MagicLvl
				haveExp, haveML = true, true
			} else {
				lastExp = msg.Exp
				lastML = msg.MagicLvl
			}
		case data.PlayerSkills:
			if !haveSkills {
				firstSkills, lastSkills = msg.Skills, msg.Skills
				haveSkills = true
			} else {
				lastSkills = msg.Skills
			}
		case data.CamMetadata:
			meta = msg
		}
	}

	// Exclude the recording character from "players seen".
	if meta.PlayerName != "" {
		delete(players, meta.PlayerName)
	}

	rec := &Record{
		Hash:       hash,
		Basename:   strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)),
		Character:  meta.PlayerName,
		ServerName: meta.ServerName,
		Duration:   meta.Duration,
		LastVisit:  meta.LastVisit,
		Monsters:   monsterCounts(monsters),
		NPCs:       sortedKeys(npcs),
		Players:    sortedKeys(players),
		IndexedAt:  time.Now().UTC(),
	}

	if haveExp {
		rec.ExpGained = int64(lastExp) - int64(firstExp)
	}
	if haveML {
		rec.MLGained = int(lastML) - int(firstML)
	}
	if haveSkills {
		skills := map[string]int{}
		for i := range firstSkills {
			gained := int(lastSkills[i].Level) - int(firstSkills[i].Level)
			if gained != 0 {
				skills[SkillNames[i]] = gained
			}
		}
		if len(skills) > 0 {
			rec.Skills = skills
		}
	}

	return rec, nil
}

func collectCreatures(tiles []data.Tile, monsters map[string]map[uint32]struct{}, npcs, players map[string]struct{}) {
	for _, t := range tiles {
		for _, th := range t.Things {
			if !th.HasCreature {
				continue
			}
			name := strings.TrimSpace(th.Creature.Name)
			if name == "" {
				continue
			}
			switch creatureKind(th.Creature.ID, name) {
			case "monster":
				ids := monsters[name]
				if ids == nil {
					ids = map[uint32]struct{}{}
					monsters[name] = ids
				}
				ids[th.Creature.ID] = struct{}{}
			case "npc":
				npcs[name] = struct{}{}
			case "player":
				players[name] = struct{}{}
			}
		}
	}
}

func monsterCounts(monsters map[string]map[uint32]struct{}) map[string]int {
	if len(monsters) == 0 {
		return nil
	}
	out := make(map[string]int, len(monsters))
	for name, ids := range monsters {
		out[name] = len(ids)
	}
	return out
}

func sortedKeys(m map[string]struct{}) []string {
	if len(m) == 0 {
		return nil
	}
	return slices.Sorted(maps.Keys(m))
}

// seekBuffer is a trivial ReadSeeker over a byte slice.
type seekBuffer struct {
	b []byte
	i int64
}

func (s *seekBuffer) Read(p []byte) (int, error) {
	if s.i >= int64(len(s.b)) {
		return 0, io.EOF
	}
	n := copy(p, s.b[s.i:])
	s.i += int64(n)
	return n, nil
}

func (s *seekBuffer) Seek(offset int64, whence int) (int64, error) {
	var abs int64
	switch whence {
	case io.SeekStart:
		abs = offset
	case io.SeekCurrent:
		abs = s.i + offset
	case io.SeekEnd:
		abs = int64(len(s.b)) + offset
	default:
		return 0, fmt.Errorf("invalid whence")
	}
	if abs < 0 {
		return 0, fmt.Errorf("negative position")
	}
	s.i = abs
	return abs, nil
}
