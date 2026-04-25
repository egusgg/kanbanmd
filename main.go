package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"kanbanmd/internal/server"
	"kanbanmd/internal/store"
	"kanbanmd/internal/watcher"
)

func main() {
	port := flag.Int("port", 7777, "starting port (falls back to next free if taken)")
	dir := flag.String("dir", "", "explicit board directory (overrides positional arg)")
	noOpen := flag.Bool("no-open", false, "don't auto-open the browser")
	flag.Parse()

	var boardDir string
	if *dir != "" {
		boardDir = *dir
	} else if flag.NArg() > 0 {
		boardDir = filepath.Join(flag.Arg(0), ".kanbanmd")
	} else {
		cfgDir, err := os.UserConfigDir()
		if err != nil {
			log.Fatalf("resolve config dir: %v", err)
		}
		boardDir = filepath.Join(cfgDir, "kanbanmd")
	}

	absDir, err := filepath.Abs(boardDir)
	if err != nil {
		log.Fatalf("resolve dir: %v", err)
	}

	st, err := store.Open(absDir)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}

	ln, err := listenWithFallback(*port)
	if err != nil {
		log.Fatalf("bind port: %v", err)
	}

	w, err := watcher.New(absDir, st)
	if err != nil {
		log.Fatalf("watcher: %v", err)
	}
	defer w.Close()

	srv := server.New(st, w)
	httpSrv := &http.Server{Handler: srv}

	url := fmt.Sprintf("http://%s", ln.Addr().String())
	fmt.Printf("\n  kanbanmd\n  \u2500\u2500\u2500\u2500\u2500\u2500\u2500\u2500\n  board : %s\n  url   : %s\n\n  Ctrl+C to stop.\n\n", absDir, url)

	go func() {
		if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Fatalf("serve: %v", err)
		}
	}()

	if !*noOpen {
		go openBrowser(url)
	}

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
	<-sigs
	fmt.Println("\n  shutting down\u2026")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)
}

func listenWithFallback(start int) (net.Listener, error) {
	for p := start; p < start+100; p++ {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
		if err == nil {
			return ln, nil
		}
	}
	return nil, fmt.Errorf("no free port in range %d-%d", start, start+99)
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}
