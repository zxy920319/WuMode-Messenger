package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Only use the two local rows from the example. No network checks.
func deckServer(t *testing.T, dir string, now *int64) *Server {
	t.Helper()
	var cfg Config
	raw, err := os.ReadFile("config.example.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if err = cfg.validate(); err != nil {
		t.Fatal(err)
	}
	var deck []Check
	for _, check := range cfg.Checks {
		if check.Name == "WuMode Deck · 进程" || check.Name == "WuMode Deck · 同步" {
			deck = append(deck, check)
		}
	}
	if len(deck) != 2 || deck[0].Target != "signals/deck.json" || deck[1].Target != "signals/sync.json" {
		t.Fatal("expected the two Deck signals")
	}
	cfg.Checks = deck
	cfg.Checks[0].Parent = ""
	for i := range cfg.Checks {
		cfg.Checks[i].Target = filepath.Join(dir, cfg.Checks[i].Target)
	}
	if err = cfg.validate(); err != nil {
		t.Fatal(err)
	}
	return testServer(t, dir, now, cfg)
}

func testServer(t *testing.T, dir string, now *int64, cfg Config) *Server {
	t.Helper()
	db, err := openStore(filepath.Join(dir, "events.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return &Server{cfg: cfg, db: db, clock: func() time.Time { return time.Unix(*now, 0) }}
}

func checkSync(t *testing.T, s *Server, state string, failures, events int) View {
	t.Helper()
	if err := s.cycle(); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest("GET", "http://localhost:19025/api/status", nil))
	var v View
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &v) != nil {
		t.Fatal(rec.Body)
	}
	r := v.Rows[1]
	t.Logf("at=%d sync=%s note=%q failures=%d events=%d", v.At, r.State, r.Note, r.Failures, len(v.Events))
	if r.State != state || r.Failures != failures || len(v.Events) != events {
		t.Fatal(v)
	}
	return v
}

func TestDeckReceipt(t *testing.T) {
	python, err := exec.LookPath("python")
	if err != nil {
		python, err = exec.LookPath("python3")
	}
	if err != nil {
		t.Skip("requires Python 3.10+ for heartbeat.py")
	}
	fixture := os.Getenv("SUPERVISOR_DECK_FIXTURE")
	if fixture == "" {
		fixture = `{"at":1790000003,"state":"ok"}`
	}
	var receipt struct{ At int64 }
	if json.Unmarshal([]byte(fixture), &receipt) != nil || receipt.At <= 0 {
		t.Fatal("invalid fixture")
	}
	dir := t.TempDir()
	now := receipt.At
	s := deckServer(t, dir, &now)
	// Use PC.read, wire encoding and receiver validation. Only Windows discovery
	// and the clock are simulated. Keep the local PC measurement frozen.
	run := exec.Command(python, "-c", `
import heartbeat as hb, json, sys
from pathlib import Path
from unittest.mock import patch
root = Path(sys.argv[1])
folder = root / "signals"
folder.mkdir()
pc = hb.PC.__new__(hb.PC)
pc.path = root / "sync.json"
pc.path.write_text(sys.argv[2])
at = json.loads(sys.argv[2])["at"]
pc.sample, pc.woke = at - 9, 0
with patch.object(hb, "deck_pids", return_value=[1]), patch.object(hb, "process_start", return_value=at-10):
    for now in range(at, at+106, 15):
        with patch.object(hb.time, "time", return_value=now):
            wire = json.dumps(pc.read()).encode() + b"\n"
            hb.accept_report(folder, "pc", wire, now)
        if now in (at+45,at+75,at+105):
            (root / str(now-at)).write_bytes((folder / "deck.json").read_bytes())
assert json.loads((folder/"sync.json").read_bytes()) == json.loads(sys.argv[2])
assert json.loads((folder/"sample.json").read_bytes())["at"] == pc.sample
`, dir, fixture)
	if out, err := run.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	parent, signal := s.cfg.Checks[0].Target, s.cfg.Checks[1].Target
	write := func(path, state string, at int64) {
		t.Helper()
		if err := os.WriteFile(path, []byte(fmt.Sprintf(`{"state":%q,"at":%d}`, state, at)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	now += 44
	write(parent, "ok", now-14)
	v := checkSync(t, s, "ok", 0, 0)
	if v.Rows[1].LastOK != now || !strings.Contains(v.Rows[1].Note, "44 秒") {
		t.Fatal(v)
	}
	for i, age := range []int64{45, 75, 105} {
		now = receipt.At + age
		raw, err := os.ReadFile(filepath.Join(dir, fmt.Sprint(age)))
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(parent, raw, 0600); err != nil {
			t.Fatal(err)
		}
		checkSync(t, s, []string{"pending", "pending", "down"}[i], i+1, i/2)
	}
	down := now
	s.db.Close()
	s = deckServer(t, dir, &now)
	if err = os.Remove(signal); err != nil {
		t.Fatal(err)
	}
	now += 10
	checkSync(t, s, "unknown", 0, 1)
	write(signal, "ok", down)
	checkSync(t, s, "unknown", 0, 1)
	write(parent, "sleep", now)
	write(signal, "ok", now)
	checkSync(t, s, "sleep", 0, 1)
	for _, state := range []string{"unknown", "fail", "fail"} {
		write(parent, state, now)
		checkSync(t, s, "unknown", 0, 1)
	}
	checkSync(t, s, "affected", 0, 2)
	now += 30
	write(parent, "ok", now)
	write(signal, "ok", now)
	v = checkSync(t, s, "ok", 0, 4)
	if v.Events[0].Name != s.cfg.Checks[1].Name || v.Events[0].Duration != now-down || v.Events[0].At != now {
		t.Fatal(v.Events)
	}
	checkSync(t, s, "ok", 0, 4)
}

func TestLossOfObserverDoesNotCreateSyncIncident(t *testing.T) {
	dir := t.TempDir()
	now := int64(1000)
	s := deckServer(t, dir, &now)
	if err := os.Mkdir(filepath.Join(dir, "signals"), 0700); err != nil {
		t.Fatal(err)
	}
	for i, data := range []string{`{"at":1000,"state":"ok"}`, `{"at":955,"state":"ok"}`} {
		if err := os.WriteFile(s.cfg.Checks[i].Target, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	checkSync(t, s, "pending", 1, 0)
	now += 30
	checkSync(t, s, "pending", 2, 0)
	now += 30
	v := checkSync(t, s, "unknown", 0, 0)
	if v.Rows[0].State != "ok" {
		t.Fatal(v)
	}
	now += 30
	v = checkSync(t, s, "unknown", 0, 0)
	if v.Rows[0].State != "unknown" {
		t.Fatal(v)
	}
}
