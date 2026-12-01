package cam

import (
	"time"
	"unicode"
)

// SkillNames matches the order of PlayerSkills in the Tibia protocol.
var SkillNames = []string{
	"Fist Fighting",
	"Club Fighting",
	"Sword Fighting",
	"Axe Fighting",
	"Distance Fighting",
	"Shielding",
	"Fishing",
}

const (
	monsterIDMin = 1 << 30 // 0x40000000
	npcIDMin     = 1 << 31 // 0x80000000
)

// Record is the indexed summary of a single CAM file.
type Record struct {
	Hash       string         `json:"hash"`
	Basename   string         `json:"basename"`
	Character  string         `json:"character"`
	ServerName string         `json:"server_name,omitempty"`
	Duration   time.Duration  `json:"duration"`
	LastVisit  time.Time      `json:"last_visit,omitempty"`
	ExpGained  int64          `json:"exp_gained"` // last - first PlayerStats.Exp
	MLGained   int            `json:"ml_gained"`
	Skills     map[string]int `json:"skills,omitempty"`   // skill name -> levels gained
	Monsters   map[string]int `json:"monsters,omitempty"` // monster name -> unique creature IDs seen
	NPCs       []string       `json:"npcs,omitempty"`
	Players    []string       `json:"players,omitempty"`
	IndexedAt  time.Time      `json:"indexed_at"`
}

// IndexStatus reports ongoing indexing progress.
type IndexStatus struct {
	Indexing  bool   `json:"indexing"`
	Total     int    `json:"total"`
	Done      int    `json:"done"`
	Remaining int    `json:"remaining"`
	Message   string `json:"message,omitempty"`
	Error     string `json:"error,omitempty"`
}

func creatureKind(id uint32, name string) string {
	if id < monsterIDMin {
		return "player"
	}
	if id >= npcIDMin {
		return "npc"
	}
	// Many OT servers assign NPCs IDs in the monster range. Retail-style naming
	// uses lowercase for monsters and capitalized names for NPCs.
	for _, r := range name {
		if unicode.IsLetter(r) {
			if unicode.IsUpper(r) {
				return "npc"
			}
			return "monster"
		}
	}
	return "monster"
}
