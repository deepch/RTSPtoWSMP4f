// RTSPtoWSMP4f plays RTSP cameras in a browser: fragmented MP4 over a
// WebSocket into Media Source Extensions, without ffmpeg.
package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/deepch/vdk/av/relay"

	"github.com/deepch/RTSPtoWSMP4f/internal/config"
	"github.com/deepch/RTSPtoWSMP4f/internal/server"
)

//go:embed web
var webFS embed.FS

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stderr); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, args []string, stderr io.Writer) error {
	cfg, err := loadConfig(args, stderr)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	hub := relay.NewHub(ctx, relay.Options{})
	for name, s := range cfg.Streams {
		err := hub.Add(name, relay.Config{
			URL:          s.URL,
			OnDemand:     s.OnDemand,
			DisableAudio: s.DisableAudio,
			Debug:        s.Debug,
			UDP:          s.UDP,
			InsecureTLS:  s.InsecureTLS,
			MaxViewers:   s.MaxViewers,
		})
		if err != nil {
			return err
		}
	}

	web, _ := fs.Sub(webFS, "web")
	srv, err := server.New(ctx, hub, server.Options{
		CORSOrigins: cfg.Server.CrossOriginDomains,
		Web:         web,
	})
	if err != nil {
		return err
	}
	httpSrv := &http.Server{Addr: cfg.Server.HTTPPort, Handler: srv, ReadHeaderTimeout: 10 * time.Second}

	errc := make(chan error, 1)
	go func() { errc <- httpSrv.ListenAndServe() }()
	log.Printf("listening on %s, %d stream(s)", cfg.Server.HTTPPort, len(cfg.Streams))

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Print("shutting down")
	cancel()
	shutdownCtx, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	err = httpSrv.Shutdown(shutdownCtx)
	hub.Wait()
	return err
}

// loadConfig reads -config, or starts with no streams (play by URL only)
// when the default config.json does not exist.
func loadConfig(args []string, stderr io.Writer) (*config.Config, error) {
	fl := flag.NewFlagSet("rtsptowsmp4f", flag.ContinueOnError)
	fl.SetOutput(stderr)
	path := fl.String("config", "config.json", "path to the config file")
	listen := fl.String("listen", config.DefaultAddr, "HTTP listen address, used without a config file")
	if err := fl.Parse(args); err != nil {
		return nil, err
	}
	explicit := false
	fl.Visit(func(f *flag.Flag) { explicit = explicit || f.Name == "config" })

	cfg, warnings, err := config.Load(*path)
	for _, w := range warnings {
		log.Print(w)
	}
	switch {
	case err == nil:
		return cfg, nil
	case explicit || !errors.Is(err, fs.ErrNotExist):
		return nil, err
	}
	log.Printf("%s not found, using flags", *path)
	cfg = &config.Config{Server: config.Server{HTTPPort: *listen}}
	return cfg, cfg.Normalize()
}
