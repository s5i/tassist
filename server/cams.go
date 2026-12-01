//go:build windows

package server

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	"github.com/s5i/tassist/cam"
	"github.com/s5i/tassist/settings"
)

func (s *Server) handleCamSettings(w http.ResponseWriter, r *http.Request) {
	serverID := s.stStorage.Preset().Server
	switch r.Method {
	case http.MethodGet:
		p := s.stStorage.CamPaths(serverID)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(struct {
			Server string `json:"server"`
			Dir    string `json:"dir"`
			Dat    string `json:"dat"`
		}{Server: serverID, Dir: p.Dir, Dat: p.Dat})
	case http.MethodPost:
		var req struct {
			Dir string `json:"dir"`
			Dat string `json:"dat"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		paths := settings.CamPaths{Dir: strings.TrimSpace(req.Dir), Dat: strings.TrimSpace(req.Dat)}
		if err := s.stStorage.SetCamPaths(serverID, paths); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if s.cams != nil {
			if err := s.cams.Configure(paths.Dir, paths.Dat); err != nil {
				// Settings saved; surface configure error but still 200 with warning.
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(struct {
					OK    bool   `json:"ok"`
					Error string `json:"error,omitempty"`
				}{OK: true, Error: err.Error()})
				return
			}
			s.cams.RequestRebuild()
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"ok":true}`))
	default:
		http.Error(w, "GET/POST only", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleCamStatus(w http.ResponseWriter, r *http.Request) {
	if s.cams == nil {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(cam.IndexStatus{})
		return
	}
	st := s.cams.Status()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(st)
}

func (s *Server) handleCamRebuild(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if s.cams == nil {
		http.Error(w, "cams indexer not ready", http.StatusServiceUnavailable)
		return
	}
	s.cams.RequestRebuildByHash()
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(`{"ok":true}`))
}

func (s *Server) handleCamSearch(w http.ResponseWriter, r *http.Request) {
	idx := s.camIndex()
	if idx == nil {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("[]"))
		return
	}
	q := r.URL.Query()
	recs, err := idx.Search(
		splitCSV(q.Get("monsters")),
		splitCSV(q.Get("npcs")),
		splitCSV(q.Get("players")),
	)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	out := make([]camListEntry, 0, len(recs))
	for _, rec := range recs {
		out = append(out, toListEntry(rec))
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

func (s *Server) handleCamAutocomplete(w http.ResponseWriter, r *http.Request) {
	idx := s.camIndex()
	if idx == nil {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("[]"))
		return
	}
	kind := r.URL.Query().Get("type")
	prefix := r.URL.Query().Get("q")
	names, err := idx.Autocomplete(kind, prefix, 25)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if names == nil {
		names = []string{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(names)
}

func (s *Server) handleCamDetail(w http.ResponseWriter, r *http.Request) {
	idx := s.camIndex()
	if idx == nil {
		http.Error(w, "index not ready", http.StatusServiceUnavailable)
		return
	}
	hash := r.URL.Query().Get("hash")
	if hash == "" {
		http.Error(w, "hash is required", http.StatusBadRequest)
		return
	}
	rec, err := idx.Get(hash)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if rec == nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(toDetail(rec))
}

func (s *Server) camIndex() *cam.Index {
	if s.cams == nil {
		return nil
	}
	return s.cams.Index()
}

func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

type camListEntry struct {
	Hash        string `json:"hash"`
	Basename    string `json:"basename"`
	Character   string `json:"character"`
	DurationSec int    `json:"duration_sec"`
}

type camNamedCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type camDetail struct {
	Hash        string          `json:"hash"`
	Basename    string          `json:"basename"`
	Character   string          `json:"character"`
	DurationSec int             `json:"duration_sec"`
	ExpGained   int64           `json:"exp_gained,omitempty"`
	MLGained    int             `json:"ml_gained,omitempty"`
	Skills      map[string]int  `json:"skills,omitempty"`
	Monsters    []camNamedCount `json:"monsters,omitempty"`
	NPCs        []string        `json:"npcs,omitempty"`
	Players     []string        `json:"players,omitempty"`
}

func toListEntry(rec *cam.Record) camListEntry {
	return camListEntry{
		Hash:        rec.Hash,
		Basename:    rec.Basename,
		Character:   rec.Character,
		DurationSec: cam.DurationSeconds(rec.Duration),
	}
}

func toDetail(rec *cam.Record) camDetail {
	return camDetail{
		Hash:        rec.Hash,
		Basename:    rec.Basename,
		Character:   rec.Character,
		DurationSec: cam.DurationSeconds(rec.Duration),
		ExpGained:   rec.ExpGained,
		MLGained:    rec.MLGained,
		Skills:      rec.Skills,
		Monsters:    namedCounts(rec.Monsters),
		NPCs:        rec.NPCs,
		Players:     rec.Players,
	}
}

func namedCounts(m map[string]int) []camNamedCount {
	if len(m) == 0 {
		return nil
	}
	out := make([]camNamedCount, 0, len(m))
	for name, count := range m {
		out = append(out, camNamedCount{Name: name, Count: count})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}
