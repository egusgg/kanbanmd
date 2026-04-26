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

	"kanbanmd/internal/hub"
	"kanbanmd/internal/server"
	"kanbanmd/internal/store"
	"kanbanmd/internal/watcher"
)

func main() {
	port := flag.Int("port", 7777, "starting port (falls back to next free if taken)")
	dir := flag.String("dir", "", "explicit board directory (overrides positional arg)")
	noOpen := flag.Bool("no-open", false, "don't auto-open the browser")
	flag.Parse()

	// Board subcommands (hub mode only, no positional arg)
	if flag.NArg() > 0 && flag.Arg(0) == "board" && *dir == "" {
		hubDir := resolveHubDir()
		boardSubcommand(hubDir, flag.Args()[1:])
		return
	}

	var boardDir string
	if *dir != "" {
		boardDir = *dir
	} else if flag.NArg() > 0 {
		boardDir = filepath.Join(flag.Arg(0), ".kanbanmd")
	}

	var st *store.Store
	var w *watcher.Watcher
	var h *hub.Hub
	var absDir string

	if boardDir != "" {
		// Single-board mode (project-local or explicit -dir)
		var err error
		absDir, err = filepath.Abs(boardDir)
		if err != nil {
			log.Fatalf("resolve dir: %v", err)
		}
		st, err = store.Open(absDir)
		if err != nil {
			log.Fatalf("open store: %v", err)
		}
		w, err = watcher.New(absDir, st)
		if err != nil {
			log.Fatalf("watcher: %v", err)
		}
	} else {
		// Hub mode — global boards
		hubDir := resolveHubDir()
		var err error
		h, err = hub.Open(hubDir)
		if err != nil {
			log.Fatalf("open hub: %v", err)
		}
		st = h.Store()
		absDir = st.Dir()

		boardDir := filepath.Join(h.BoardsDir(), h.Current())
		onChange := func(base string) {
			if base == "master-board.md" {
				return
			}
			if err := h.Store().Reload(); err != nil {
				log.Printf("watcher reload: %v", err)
			}
		}
		w, err = watcher.NewMulti(
			[]string{hubDir, boardDir, filepath.Join(boardDir, "cards")},
			st,
			onChange,
		)
		if err != nil {
			log.Fatalf("watcher: %v", err)
		}
	}

	defer w.Close()

	ln, err := listenWithFallback(*port)
	if err != nil {
		log.Fatalf("bind port: %v", err)
	}

	srv := server.New(st, w, h)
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

func resolveHubDir() string {
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		log.Fatalf("resolve config dir: %v", err)
	}
	return filepath.Join(cfgDir, "kanbanmd")
}

func boardSubcommand(hubDir string, args []string) {
	if len(args) == 0 {
		log.Fatalf("usage: kanbanmd board <list|create|switch|rename|delete>")
	}
	cmd := args[0]

	switch cmd {
	case "list":
		h, err := hub.Open(hubDir)
		if err != nil {
			log.Fatalf("open hub: %v", err)
		}
		for _, b := range h.List() {
			m := ""
			if b.Current {
				m = " ←"
			}
			fmt.Printf("  %s%s\n", b.Name, m)
		}
	case "create":
		if len(args) < 2 {
			log.Fatalf("usage: kanbanmd board create <name>")
		}
		h, err := hub.Open(hubDir)
		if err != nil {
			log.Fatalf("open hub: %v", err)
		}
		if _, err := h.Create(args[1]); err != nil {
			log.Fatalf("create board: %v", err)
		}
		fmt.Printf("created board %q\n", args[1])
	case "switch":
		if len(args) < 2 {
			log.Fatalf("usage: kanbanmd board switch <name>")
		}
		h, err := hub.Open(hubDir)
		if err != nil {
			log.Fatalf("open hub: %v", err)
		}
		slug := store.Slug(args[1])
		if _, err := h.Switch(slug); err != nil {
			log.Fatalf("switch board: %v", err)
		}
		fmt.Printf("switched to board %q\n", args[1])
	case "rename":
		if len(args) < 3 {
			log.Fatalf("usage: kanbanmd board rename <old-name> <new-name>")
		}
		h, err := hub.Open(hubDir)
		if err != nil {
			log.Fatalf("open hub: %v", err)
		}
		slug := store.Slug(args[1])
		if err := h.Rename(slug, args[2]); err != nil {
			log.Fatalf("rename board: %v", err)
		}
		fmt.Printf("renamed board %q to %q\n", args[1], args[2])
	case "delete":
		if len(args) < 2 {
			log.Fatalf("usage: kanbanmd board delete <name>")
		}
		h, err := hub.Open(hubDir)
		if err != nil {
			log.Fatalf("open hub: %v", err)
		}
		slug := store.Slug(args[1])
		if err := h.Delete(slug); err != nil {
			log.Fatalf("delete board: %v", err)
		}
		fmt.Printf("deleted board %q\n", args[1])
	default:
		log.Fatalf("unknown board subcommand: %s (use: list, create, switch, rename, delete)", cmd)
	}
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
