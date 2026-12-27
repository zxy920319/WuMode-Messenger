package main

import (
	"context"
	"github.com/eclipse/paho.mqtt.golang/packets"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Minimal loopback broker: only acknowledge one subscription and echo the test message.
func TestRoundtrip(t *testing.T) {
	t.Setenv("SV_TEST", "example")
	t.Setenv("SV_TEST_USER", "probe")
	for _, mode := range []string{"ok", "denied", "wrong", "retained", "puback", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			got := probe(ctx, Check{Kind: "mqtt", Target: testBroker(t, mode), TokenEnv: "SV_TEST"})
			if (mode == "ok" && got.State != "ok") || (mode != "ok" && got.State != "fail") {
				t.Fatal(got)
			}
		})
	}
}

func testBroker(t *testing.T, mode string) string {
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		c, e := ln.Accept()
		if e != nil {
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(4 * time.Second))
		for {
			packet, e := packets.ReadPacket(c)
			if e != nil {
				return
			}
			switch m := packet.(type) {
			case *packets.ConnectPacket:
				if m.Username != "probe" || string(m.Password) != "example" {
					return
				}
				packets.NewControlPacket(packets.Connack).Write(c)
			case *packets.SubscribePacket:
				a := packets.NewControlPacket(packets.Suback).(*packets.SubackPacket)
				a.MessageID = m.MessageID
				a.ReturnCodes = []byte{1}
				if mode == "denied" {
					a.ReturnCodes[0] = 0x80
				}
				a.Write(c)
			case *packets.PublishPacket:
				if m.Retain || m.Qos != 1 || m.TopicName != "wumode/supervisor/probe" {
					return
				}
				if mode == "timeout" {
					continue
				}
				a := packets.NewControlPacket(packets.Puback).(*packets.PubackPacket)
				a.MessageID = m.MessageID
				a.Write(c)
				switch mode {
				case "puback":
					continue
				case "wrong":
					m.Payload = []byte("previous")
				case "retained":
					m.Retain = true
				}
				m.Write(c)
			}
		}
	}()
	return "tcp://" + ln.Addr().String()
}

func TestIndependentBrokerRecovery(t *testing.T) {
	t.Setenv("SV_TEST", "example")
	t.Setenv("SV_TEST_USER", "probe")
	dir := t.TempDir()
	path := filepath.Join(dir, "messenger.json")
	if err := os.WriteFile(path, []byte(`{"at":1000,"state":"fail"}`), 0600); err != nil {
		t.Fatal(err)
	}
	now := int64(1000)
	s := testServer(t, dir, &now, Config{Interval: 30, Checks: []Check{
		{Name: "Messenger", Kind: "observation", Target: path, MaxAge: 600},
		{Name: "Hub", Kind: "unknown"},
		{Name: "HA", Kind: "unknown"},
		{Name: "MQTT", Kind: "mqtt", TokenEnv: "SV_TEST"},
	}})
	for i, mode := range []string{"ok", "ok", "ok", "denied", "denied", "denied", "ok", "ok"} {
		s.cfg.Checks[3].Target = testBroker(t, mode)
		if err := s.cycle(); err != nil {
			t.Fatal(err)
		}
		if i >= 2 && s.view.Rows[0].State != "down" {
			t.Fatal(s.view)
		}
		if mode == "ok" && s.view.Rows[3].State != "ok" {
			t.Fatal(s.view)
		}
		if i == 5 && s.view.Rows[3].State != "down" {
			t.Fatal(s.view)
		}
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest("GET", "http://localhost:19025/", nil))
		if rec.Code != 200 {
			t.Fatal(rec.Code)
		}
		now += 30
	}
	events := s.view.Events
	if len(events) != 3 || events[0].Name != "MQTT" || events[0].State != "ok" || events[0].Duration != 30 || events[1].Name != "MQTT" || events[1].State != "down" {
		t.Fatal(events)
	}
}

func TestNoAnonymousMQTT(t *testing.T) {
	ln, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	p := Check{Kind: "mqtt", Target: "tcp://" + ln.Addr().String()}
	for _, tc := range [][3]string{{"", "", ""}, {"SV_TEST", "probe", ""}, {"SV_TEST", "", "password"}} {
		p.TokenEnv = tc[0]
		t.Setenv("SV_TEST_USER", tc[1])
		t.Setenv("SV_TEST", tc[2])
		if got := probe(context.Background(), p); got.State != "unknown" {
			t.Fatal(got)
		}
	}
	ln.SetDeadline(time.Now().Add(50 * time.Millisecond))
	if c, err := ln.Accept(); err == nil {
		c.Close()
		t.Fatal("attempted anonymous connection")
	}
}
