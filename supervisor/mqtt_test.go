package main

import (
	"context"
	"github.com/eclipse/paho.mqtt.golang/packets"
	"net"
	"testing"
	"time"
)

// Minimal loopback broker: only acknowledge one subscription and echo the test message.
func TestRoundtrip(t *testing.T) {
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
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
				packets.NewControlPacket(packets.Connack).Write(c)
			case *packets.SubscribePacket:
				a := packets.NewControlPacket(packets.Suback).(*packets.SubackPacket)
				a.MessageID = m.MessageID
				a.ReturnCodes = []byte{1}
				a.Write(c)
			case *packets.PublishPacket:
				if m.Retain || m.TopicName != "wumode/supervisor/probe" {
					return
				}
				a := packets.NewControlPacket(packets.Puback).(*packets.PubackPacket)
				a.MessageID = m.MessageID
				a.Write(c)
				m.Write(c)
			}
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if got := probe(ctx, Check{Kind: "mqtt", Target: "tcp://" + ln.Addr().String()}); got.State != "ok" {
		t.Fatal(got)
	}
}
