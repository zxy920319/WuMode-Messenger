package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestIncident(t *testing.T) {
	r := Row{Name: "x"}
	var e *Event
	for i := 1; i <= 3; i++ {
		r, e = update(r, Result{"fail", "timeout"}, Row{}, int64(i))
		if (i == 3) != (e != nil) {
			t.Fatal(r)
		}
	}
	r, e = update(r, Result{"fail", ""}, Row{State: "down"}, 4)
	if e != nil || r.State != "affected" {
		t.Fatal(r)
	}
	r, e = update(r, Result{"unknown", ""}, Row{}, 5)
	if e != nil {
		t.Fatal(e)
	}
	r, e = update(r, Result{"ok", ""}, Row{}, 6)
	if e == nil || e.Duration != 3 || r.Since != 0 {
		t.Fatal(r)
	}
	r, e = update(r, Result{"fail", ""}, Row{State: "sleep"}, 7)
	if r.State != "sleep" || e != nil {
		t.Fatal(r)
	}
}
func TestSignal(t *testing.T) {
	f := filepath.Join(t.TempDir(), "sample")
	for _, tc := range []struct {
		age   int
		state string
	}{{0, "sleep"}, {200, "fail"}, {-120, "unknown"}} {
		if err := os.WriteFile(f, []byte(fmt.Sprintf(`{"at":%d,"state":"sleep"}`, time.Now().Unix()-int64(tc.age))), 0600); err != nil {
			t.Fatal(err)
		}
		if got := probe(context.Background(), Check{Kind: "signal", Target: f}); got.State != tc.state {
			t.Fatal(got)
		}
	}
}
func TestEndToEnd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ready") }))
	defer upstream.Close()
	cfg := Config{Listen: "127.0.0.1:8000", Interval: 10, Checks: []Check{{Name: "Hub", Kind: "http", Target: upstream.URL, Expect: "wrong"}}}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	db, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{cfg: cfg, db: db}
	if _, err = db.Exec("INSERT INTO events VALUES('old','down','',1,0)"); err != nil {
		t.Fatal(err)
	}
	check := func(method, host string, want int) {
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest(method, "http://"+host+"/api/status", nil))
		if rec.Code != want {
			t.Fatal(rec.Code)
		}
	}
	check("GET", "localhost:8000", 503)
	for range 4 {
		if err = s.cycle(); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.view.Events) != 1 || s.view.Rows[0].State != "down" {
		t.Fatal(s.view)
	}
	check("GET", "localhost:8000", 200)
	check("POST", "localhost:8000", 405)
	check("GET", "other:8000", 403)
	db.Close()
	db, err = openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg.Checks[0].Expect = "ready"
	s = &Server{cfg: cfg, db: db}
	if err = s.cycle(); err != nil {
		t.Fatal(err)
	}
	if len(s.view.Events) != 2 || s.view.Events[0].State != "ok" {
		t.Fatal(s.view)
	}
}
