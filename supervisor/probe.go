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
	"net/url"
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
		res, _ := readSignal(p, time.Now().Unix())
		return res
	case "mqtt":
		return roundtrip(ctx, p)
	}
	return Result{"unknown", "未接入有效信号"}
}

func readSignal(p Check, now int64) (Result, int64) {
	b, e := os.ReadFile(p.Target)
	var sample struct {
		At    int64
		State string
	}
	if e != nil || json.Unmarshal(b, &sample) != nil || sample.At <= 0 {
		return Result{"unknown", "尚无有效信号"}, 0
	}
	age := now - sample.At
	if age < -5 {
		return Result{"unknown", "采样时钟超前"}, 0
	}
	limit := p.MaxAge
	if limit <= 0 {
		limit = 120
	}
	if p.RequireParentOK {
		switch sample.State {
		case "fail":
			return Result{"fail", fmt.Sprintf("Deck 报告同步异常 · 首次观察距本次检查 %d 秒", max(age, 0))}, sample.At
		case "ok":
			note := fmt.Sprintf("远端样本距本次检查 %d 秒", max(age, 0))
			if age > int64(limit) {
				return Result{"fail", note + " · 已过期"}, sample.At
			}
			return Result{"ok", note}, sample.At
		default:
			return Result{"unknown", "尚无有效同步证据"}, 0
		}
	}
	if age > int64(limit) {
		if p.Kind == "observation" {
			return Result{"unknown", "观察端未更新，无法判断目标状态"}, sample.At
		}
		return Result{"fail", fmt.Sprintf("采样已过期 · %d 秒", age)}, sample.At
	}
	switch sample.State {
	case "sleep":
		return Result{"sleep", "收到明确休眠信号"}, sample.At
	case "ok":
		if p.Kind == "observation" {
			return Result{"ok", fmt.Sprintf("仅确认运行状态 · %d 秒前", age)}, sample.At
		}
		return Result{"ok", fmt.Sprintf("有效心跳 · %d 秒前", age)}, sample.At
	case "fail":
		return Result{"fail", "来源报告异常"}, sample.At
	}
	return Result{"unknown", "未接入有效信号"}, sample.At
}
func roundtrip(ctx context.Context, p Check) Result {
	u, err := url.Parse(p.Target)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "ssl" && !(u.Scheme == "tcp" && u.Hostname() == "127.0.0.1" && u.Port() != "")) {
		return Result{"unknown", "MQTT 仅允许 TLS 或本机代理"}
	}
	user, password := os.Getenv(p.TokenEnv+"_USER"), os.Getenv(p.TokenEnv)
	if p.TokenEnv == "" || strings.TrimSpace(user) == "" || password == "" {
		return Result{"unknown", "未配置 MQTT 凭据"}
	}
	var buf [12]byte
	rand.Read(buf[:])
	nonce := hex.EncodeToString(buf[:])
	opts := mqtt.NewClientOptions().AddBroker(p.Target).SetClientID("sv" + nonce[:18]).SetAutoReconnect(false).SetConnectTimeout(3 * time.Second)
	opts.SetUsername(user).SetPassword(password)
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
		if m.Topic() == topic && !m.Retained() && string(m.Payload()) == nonce {
			select {
			case got <- struct{}{}:
			default:
			}
		}
	})
	if !wait(sub) {
		return Result{"fail", "MQTT 测试主题订阅失败"}
	}
	// Paho completes the token even if the broker denies this subscription.
	granted, ok := sub.(*mqtt.SubscribeToken).Result()[topic]
	if !ok || granted > 1 || !wait(c.Publish(topic, 1, false, nonce)) {
		return Result{"fail", "MQTT 测试主题不可用"}
	}
	select {
	case <-got:
		return Result{"ok", "MQTT 测试主题往返成功"}
	case <-ctx.Done():
		return Result{"fail", "未收到本次测试回执"}
	}
}
