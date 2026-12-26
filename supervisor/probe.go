package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

var client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func probe(ctx context.Context, p Check) Result {
	switch p.Kind {
	case "self":
		return Result{"ok", "采集循环和本地事件库可用"}
	case "ping":
		if net.ParseIP(p.Target) == nil {
			return Result{"unknown", "需要 IP 地址"}
		}
		path, e := exec.LookPath("ping")
		if e != nil {
			return Result{"unknown", "缺少 ping"}
		}
		if exec.CommandContext(ctx, path, "-c", "1", "-W", "2", p.Target).Run() != nil {
			if p.SleepFile != "" && probe(ctx, Check{Kind: "signal", Target: p.SleepFile, MaxAge: p.MaxAge}).State == "sleep" {
				return Result{"sleep", "有明确的休眠记录"}
			}
			return Result{"fail", "未收到 ICMP 回应，无法判断是否关机"}
		}
		return Result{"ok", "收到 ICMP 回应"}
	case "tcp":
		conn, e := (&net.Dialer{}).DialContext(ctx, "tcp", p.Target)
		if e != nil {
			return Result{"fail", "TCP 连接失败"}
		}
		conn.Close()
		return Result{"ok", "仅验证 TCP 连接"}
	case "http":
		req, e := http.NewRequestWithContext(ctx, "GET", p.Target, nil)
		if e != nil {
			return Result{"unknown", "地址配置错误"}
		}
		if p.TokenEnv != "" {
			token := os.Getenv(p.TokenEnv)
			if token == "" || req.URL.Scheme != "https" && !net.ParseIP(req.URL.Hostname()).IsLoopback() {
				return Result{"unknown", "需要令牌和受保护的连接"}
			}
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, e := client.Do(req)
		if e != nil {
			return Result{"fail", "HTTP 请求失败或超时"}
		}
		defer resp.Body.Close()
		if resp.StatusCode == 401 || resp.StatusCode == 403 {
			return Result{"unknown", "检查权限不足"}
		}
		code := fmt.Sprintf("HTTP %d", resp.StatusCode)
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return Result{"fail", code}
		}
		if p.Expect != "" {
			b, e := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			if e != nil || !strings.Contains(string(b), p.Expect) {
				return Result{"fail", "返回内容不符合预期"}
			}
			code += " · 响应内容匹配"
		}
		return Result{"ok", code}
	case "signal", "observation":
		b, e := os.ReadFile(p.Target)
		var sample struct {
			At    int64
			State string
		}
		if e != nil || json.Unmarshal(b, &sample) != nil || sample.At <= 0 {
			return Result{"unknown", "尚无有效心跳"}
		}
		age := time.Now().Unix() - sample.At
		if age < -5 {
			return Result{"unknown", "采样时钟超前"}
		}
		limit := p.MaxAge
		if limit <= 0 {
			limit = 120
		}
		if age > int64(limit) {
			if p.Kind == "observation" {
				return Result{"unknown", "观察端未更新，无法判断目标状态"}
			}
			return Result{"fail", fmt.Sprintf("采样已过期 · %d 秒", age)}
		}
		switch sample.State {
		case "sleep":
			return Result{"sleep", "收到明确休眠信号"}
		case "ok":
			if p.Kind == "observation" {
				return Result{"ok", fmt.Sprintf("仅确认运行状态 · %d 秒前", age)}
			}
			return Result{"ok", fmt.Sprintf("有效心跳 · %d 秒前", age)}
		case "fail":
			return Result{"fail", "来源报告异常"}
		}
	case "mqtt":
		return roundtrip(ctx, p)
	}
	return Result{"unknown", "未接入有效信号"}
}
func roundtrip(ctx context.Context, p Check) Result {
	if !strings.HasPrefix(p.Target, "ssl://") && !strings.HasPrefix(p.Target, "tcp://127.0.0.1:") {
		return Result{"unknown", "MQTT 仅允许 TLS 或本机代理"}
	}
	var buf [12]byte
	rand.Read(buf[:])
	nonce := hex.EncodeToString(buf[:])
	opts := mqtt.NewClientOptions().AddBroker(p.Target).SetClientID("sv" + nonce[:18]).SetAutoReconnect(false).SetConnectTimeout(3 * time.Second)
	if p.TokenEnv != "" {
		if os.Getenv(p.TokenEnv) == "" {
			return Result{"unknown", "未配置 MQTT 凭据"}
		}
		opts.SetUsername(os.Getenv(p.TokenEnv + "_USER")).SetPassword(os.Getenv(p.TokenEnv))
	}
	c := mqtt.NewClient(opts)
	defer c.Disconnect(50)
	wait := func(t mqtt.Token) bool {
		select {
		case <-t.Done():
			return t.Error() == nil
		case <-ctx.Done():
			return false
		}
	}
	if !wait(c.Connect()) {
		return Result{"fail", "MQTT 连接失败"}
	}
	const topic = "wumode/supervisor/probe"
	got := make(chan struct{}, 1)
	sub := c.Subscribe(topic, 1, func(_ mqtt.Client, m mqtt.Message) {
		if !m.Retained() && string(m.Payload()) == nonce {
			select {
			case got <- struct{}{}:
			default:
			}
		}
	})
	if !wait(sub) || !wait(c.Publish(topic, 1, false, nonce)) {
		return Result{"fail", "MQTT 测试主题不可用"}
	}
	select {
	case <-got:
		return Result{"ok", "MQTT 测试主题往返成功"}
	case <-ctx.Done():
		return Result{"fail", "未收到本次测试回执"}
	}
}
