package main

import (
	"context"
	"flag"
	"github.com/FengQiZihang/VoiceBridge/internal/desktop"
	"github.com/FengQiZihang/VoiceBridge/internal/platform"
	"os"
	"os/signal"
)

var defaultRelay string

func main() {
	relay := flag.String("relay", "", "Your own HTTP(S) relay URL")
	config := flag.String("config", "", "Private JSON file containing relay and access_key")
	noOpen := flag.Bool("no-open", false, "Do not open browser at startup")
	connectionFile := flag.String("connection-file", "", "Write the private local connection URL for testing")
	check := flag.String("desktop-check", "", "Write native clipboard and paste verification JSON")
	target := flag.String("check-target", "", "Internal desktop check target")
	verifyPID := flag.Uint("verify-target-pid", 0, "Limit paste verification to one dedicated test process")
	flag.Parse()
	if *target != "" {
		platform.CheckTarget(*target)
		return
	}
	if *check != "" {
		if !platform.DesktopCheck(*check) {
			os.Exit(1)
		}
		return
	}
	platform.RestrictTarget(uint32(*verifyPID))
	settings, e := loadSettings(*config, *relay)
	if e != nil {
		platform.Alert(e.Error())
		return
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	c, e := desktop.NewWithAccessKey(settings.Relay, settings.AccessKey, platform.Paste)
	if e != nil {
		platform.Alert(e.Error())
		return
	}
	c.Cancel = cancel
	if e = c.Listen(ctx); e != nil {
		platform.Alert("无法启动本机连接页：" + e.Error())
		return
	}
	if *connectionFile != "" {
		if err := os.WriteFile(*connectionFile, []byte(c.URL), 0600); err != nil {
			platform.Alert("无法写入测试连接文件")
			return
		}
		defer os.Remove(*connectionFile)
	}
	done := make(chan struct{})
	go func() { defer close(done); c.Loop(ctx) }()
	if !*noOpen {
		platform.Open(c.URL)
	}
	platform.Tray(ctx, func() { platform.Open(c.URL) }, c.TogglePause, cancel)
	cancel()
	<-done
}
