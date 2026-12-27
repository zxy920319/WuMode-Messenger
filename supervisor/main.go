package main

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	_ "modernc.org/sqlite"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

//go:embed index.html
var page []byte

type Config struct {
	Listen   string
	Interval int
	Checks   []Check
}
type Check struct {
	Name, Kind, Target, Parent, Expect, TokenEnv, SleepFile string
	MaxAge                                                  int
	RequireParentOK                                         bool
	ParentMaxAge                                            int
}
type Result struct{ State, Note string }
type Row struct {
	Name string
	Result
	Failures          int
	LastOK, Since, Ms int64
}
type Event struct {
	Name, State, Note string
	At, Duration      int64
}
type View struct {
	At       int64
	Interval int
	Rows     []Row
	Events   []Event
}
type Server struct {
	cfg   Config
	db    *sql.DB
	mu    sync.RWMutex
	view  View
	clock func() time.Time
}

func (c Config) validate() error {
	host, _, err := net.SplitHostPort(c.Listen)
	if err != nil || !net.ParseIP(host).IsLoopback() || c.Interval < 10 || c.Interval > 3600 || len(c.Checks) == 0 {
		return fmt.Errorf("require loopback address, checks and 10–3600 s interval")
	}
	seen := map[string]string{}
	for _, p := range c.Checks {
		if p.Name == "" || seen[p.Name] != "" || p.Parent != "" && seen[p.Parent] == "" {
			return fmt.Errorf("duplicate, empty name or missing earlier parent for %q", p.Name)
		}
		if p.RequireParentOK && (p.Kind != "signal" || seen[p.Parent] != "observation" || p.ParentMaxAge <= 0) {
			return fmt.Errorf("require an earlier observation and positive ParentMaxAge for %s", p.Name)
		}
		seen[p.Name] = p.Kind
		switch p.Kind {
		case "self", "unknown":
		case "ping", "http", "tcp", "signal", "observation", "mqtt":
			if p.Target == "" {
				return fmt.Errorf("missing target for %s", p.Name)
			}
		default:
			return fmt.Errorf("invalid kind %q", p.Kind)
		}
	}
	return nil
}

func openStore(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec("CREATE TABLE IF NOT EXISTS events(name TEXT,state TEXT,note TEXT,at INTEGER,duration INTEGER); CREATE INDEX IF NOT EXISTS bytime ON events(at);CREATE TABLE IF NOT EXISTS active(name TEXT PRIMARY KEY,since INTEGER)")
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// Only a successful sample resolves an incident. Unknown observations never do.
func update(old Row, res Result, parent Row, now int64) (Row, *Event) {
	r := old
	r.Result = res
	if res.State == "fail" {
		r.Failures++
		switch parent.State {
		case "sleep":
			r.Result = Result{"sleep", "上级已休眠，暂停判断"}
		case "down", "affected":
			r.Result = Result{"affected", "上级异常 · " + parent.Name}
		default:
			if r.Since != 0 || r.Failures >= 3 {
				r.State = "down"
			} else {
				r.State = "pending"
			}
		}
	} else {
		r.Failures = 0
	}
	if res.State == "ok" {
		r.LastOK = now
	}
	if r.State == "down" && r.Since == 0 {
		r.Since = now
		return r, &Event{r.Name, "down", r.Note, now, 0}
	}
	if r.State == "ok" && r.Since != 0 {
		r.Since = 0
		return r, &Event{r.Name, "ok", "检查恢复正常", now, now - old.Since}
	}
	return r, nil
}
func (s *Server) save(v *View, changes []Event) error {
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	for _, ev := range changes {
		if _, e = tx.Exec("INSERT INTO events VALUES(?,?,?,?,?)", ev.Name, ev.State, ev.Note, ev.At, ev.Duration); e != nil {
			return e
		}
		if ev.State == "down" {
			_, e = tx.Exec("INSERT OR REPLACE INTO active VALUES(?,?)", ev.Name, ev.At)
		} else {
			_, e = tx.Exec("DELETE FROM active WHERE name=?", ev.Name)
		}
		if e != nil {
			return e
		}
	}
	if _, e = tx.Exec("DELETE FROM events WHERE at < ?", v.At-30*86400); e != nil {
		return e
	}
	rows, e := tx.Query("SELECT name,state,note,at,duration FROM events ORDER BY at DESC,rowid DESC LIMIT 100")
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var ev Event
		if e = rows.Scan(&ev.Name, &ev.State, &ev.Note, &ev.At, &ev.Duration); e != nil {
			return e
		}
		v.Events = append(v.Events, ev)
	}
	if e = rows.Err(); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Server) now() int64 {
	if s.clock != nil {
		return s.clock().Unix()
	}
	return time.Now().Unix()
}

func (s *Server) cycle() error {
	now := s.now()
	n := len(s.cfg.Checks)
	raw := make([]Result, n)
	sampled := make([]int64, n)
	ms := make([]int64, n)
	var wg sync.WaitGroup
	for i, p := range s.cfg.Checks {
		wg.Go(func() {
			start := time.Now()
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			if p.Kind == "signal" || p.Kind == "observation" {
				raw[i], sampled[i] = readSignal(p, now)
			} else {
				raw[i] = probe(ctx, p)
			}
			ms[i] = time.Since(start).Milliseconds()
		})
	}
	wg.Wait()
	v := View{At: now, Interval: s.cfg.Interval}
	byName := map[string]Row{}
	observed := map[string]int64{}
	var changes []Event
	for i, p := range s.cfg.Checks {
		old := Row{Name: p.Name}
		if s.view.At > 0 {
			old = s.view.Rows[i]
		} else {
			e := s.db.QueryRow("SELECT since FROM active WHERE name=?", p.Name).Scan(&old.Since)
			if e != nil && e != sql.ErrNoRows {
				return e
			}
		}
		parent := byName[p.Parent]
		if p.RequireParentOK {
			switch parent.State {
			case "sleep":
				raw[i] = Result{"sleep", "上级已休眠，暂停判断"}
			case "down", "affected":
				raw[i] = Result{"affected", "上级异常 · " + parent.Name}
			case "ok":
				if now-observed[p.Parent] > int64(p.ParentMaxAge) {
					raw[i] = Result{"unknown", "进程观察未及时更新"}
				} else if raw[i].State == "ok" && sampled[i] <= old.Since {
					raw[i] = Result{"unknown", "等待故障后的新样本"}
				}
			default:
				raw[i] = Result{"unknown", "进程状态未确认"}
			}
		}
		observed[p.Name] = sampled[i]
		r, event := update(old, raw[i], parent, v.At)
		r.Ms = ms[i]
		if event != nil {
			changes = append(changes, *event)
		}
		byName[p.Name] = r
		v.Rows = append(v.Rows, r)
	}
	if e := s.save(&v, changes); e != nil {
		return e
	}
	s.mu.Lock()
	s.view = v
	s.mu.Unlock()
	return nil
}
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'")
	host, _, _ := net.SplitHostPort(r.Host)
	if host != "localhost" && !net.ParseIP(host).IsLoopback() {
		http.Error(w, "local access only", 403)
		return
	}
	if r.Method != "GET" {
		http.Error(w, "read only", 405)
		return
	}
	switch r.URL.Path {
	case "/":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	case "/api/status":
		s.mu.RLock()
		v := s.view
		s.mu.RUnlock()
		if v.At == 0 || s.now()-v.At > int64(2*s.cfg.Interval+10) {
			http.Error(w, "no current samples", 503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	default:
		http.NotFound(w, r)
	}
}
func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: supervisor config.json")
	}
	f, e := os.Open(os.Args[1])
	if e != nil {
		log.Fatal(e)
	}
	defer f.Close()
	var cfg Config
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if e = dec.Decode(&cfg); e != nil {
		log.Fatal(e)
	}
	if e = cfg.validate(); e != nil {
		log.Fatal(e)
	}
	db, e := openStore("events.db")
	if e != nil {
		log.Fatal(e)
	}
	defer db.Close()
	s := &Server{cfg: cfg, db: db}
	ln, e := net.Listen("tcp", cfg.Listen)
	if e != nil {
		log.Fatal(e)
	}
	go func() {
		tick := time.NewTicker(time.Duration(cfg.Interval) * time.Second)
		defer tick.Stop()
		for {
			if err := s.cycle(); err != nil {
				log.Print(err)
			}
			<-tick.C
		}
	}()
	log.Print("WuMode Supervisor on ", ln.Addr())
	srv := http.Server{Handler: s, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second}
	log.Fatal(srv.Serve(ln))
}
