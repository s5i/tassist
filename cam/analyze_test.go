package cam

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/s5i/tcam/dat"
)

func TestAnalyzeTibiantisCam(t *testing.T) {
	datPath := findTestdata(t, "Tibiantis.dat")
	camPath := findTestdata(t, "tibiantis.cam")

	f, err := os.Open(datPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	datFile, err := dat.Read(f)
	if err != nil {
		t.Fatal(err)
	}

	rec, err := Analyze(camPath, datFile)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Hash == "" {
		t.Fatal("expected hash")
	}
	if rec.Character == "" {
		t.Fatal("expected character")
	}
	if rec.Duration <= 0 {
		t.Fatalf("expected positive duration, got %v", rec.Duration)
	}
	totalMonsters := 0
	for _, n := range rec.Monsters {
		totalMonsters += n
	}
	t.Logf("character=%s duration=%v monsterTypes=%d monsterUniques=%d npcs=%d players=%d exp=%d ml=%d",
		rec.Character, rec.Duration, len(rec.Monsters), totalMonsters, len(rec.NPCs), len(rec.Players), rec.ExpGained, rec.MLGained)
	if len(rec.Monsters) == 0 {
		t.Fatal("expected some monsters")
	}
}

func TestIndexSearch(t *testing.T) {
	dir := t.TempDir()
	idx, err := OpenIndex(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()

	if err := idx.Put(&Record{
		Hash:     "aaa",
		Basename: "cam1",
		Monsters: map[string]int{"Demon": 3, "Warlock": 1},
		NPCs:     []string{"Muzir"},
		Players:  []string{"Alice"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := idx.Put(&Record{
		Hash:     "bbb",
		Basename: "cam2",
		Monsters: map[string]int{"Demon": 2},
		Players:  []string{"Bob"},
	}); err != nil {
		t.Fatal(err)
	}

	has, err := idx.HasBasename("cam1")
	if err != nil || !has {
		t.Fatalf("HasBasename(cam1)=%v err=%v", has, err)
	}
	has, err = idx.HasBasename("missing")
	if err != nil || has {
		t.Fatalf("HasBasename(missing)=%v err=%v", has, err)
	}

	recs, err := idx.Search([]string{"Demon", "Warlock"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].Hash != "aaa" {
		t.Fatalf("AND monster search: got %+v", recs)
	}

	names, err := idx.Autocomplete("monster", "De", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 1 || names[0] != "Demon" {
		t.Fatalf("autocomplete: got %v", names)
	}
}

func findTestdata(t *testing.T, name string) string {
	t.Helper()
	candidates := []string{
		filepath.Join("..", "..", "tcam", "cam", "testdata", name),
		filepath.Join("/home/shyym/github.com/s5i/tcam/cam/testdata", name),
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	t.Skipf("testdata %s not found", name)
	return ""
}
