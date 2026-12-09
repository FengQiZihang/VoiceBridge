package main

import (
	"context"
	"flag"
	"github.com/FengQiZihang/VoiceBridge/internal/relay"
	"github.com/FengQiZihang/VoiceBridge/web"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

func main() {
	addr := flag.String("listen", "127.0.0.1:18765", "HTTP listen address")
	flag.Parse()
	accessKey := strings.TrimSpace(os.Getenv("VOICEBRIDGE_ACCESS_KEY"))
	if len(accessKey) < 32 {
		log.Fatal("Set VOICEBRIDGE_ACCESS_KEY to a random key of at least 32 characters")
	}
	api := relay.NewWithAccessKey(accessKey)
	done := make(chan struct{})
	defer close(done)
	go api.RunCleanup(done)
	assets, _ := fs.Sub(web.Files, "phone")
	files := http.FileServer(http.FS(assets))
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; frame-ancestors 'none'; form-action 'none'; base-uri 'none'")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			api.ServeHTTP(w, r)
		} else {
			w.Header().Set("Cache-Control", "no-store")
			files.ServeHTTP(w, r)
		}
	})
	srv := &http.Server{Addr: *addr, Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	go func() {
		c := make(chan os.Signal, 1)
		signal.Notify(c, os.Interrupt, syscall.SIGTERM)
		<-c
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()
	log.Printf("VoiceBridge relay listening on %s", *addr)
	if e := srv.ListenAndServe(); e != nil && e != http.ErrServerClosed {
		log.Fatal(e)
	}
}
