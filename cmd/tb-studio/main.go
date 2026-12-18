package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"

	"github.com/leonardo-moraes360/toolbelt/internal/studio"
	"github.com/leonardo-moraes360/toolbelt/internal/version"
	studioassets "github.com/leonardo-moraes360/toolbelt/studio"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "tb-studio: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		dir     = flag.String("dir", ".", "repository root directory")
		addr    = flag.String("addr", "127.0.0.1:0", "loopback listen address (127.0.0.1:<port> or [::1]:<port>)")
		tbBin   = flag.String("tb", "tb", "path to the Layer-1 tb binary")
		noOpen  = flag.Bool("no-open", false, "do not automatically open the browser")
		showVer = flag.Bool("version", false, "print version and exit")
	)
	flag.Parse()

	if *showVer {
		fmt.Printf("tb-studio %s (commit %s)\n", version.Version, version.Commit)
		return nil
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg := &studio.Config{
		WorkDir: *dir,
		TBBin:   *tbBin,
		Assets:  studioassets.Assets,
	}

	return studio.ListenAndServe(ctx, *addr, cfg, func(u string) {
		fmt.Printf("Toolbelt Studio (Layer 2 companion · loopback only)\n")
		fmt.Printf("  URL:  %s\n", u)
		fmt.Printf("  Repo: %s\n", *dir)
		fmt.Printf("  Core: %s (100%% local, zero-network)\n", *tbBin)
		fmt.Printf("Press Ctrl+C to stop.\n")
		if !*noOpen {
			openBrowser(u)
		}
	})
}

func openBrowser(rawURL string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("/usr/bin/open", rawURL) // #nosec G204,G702 -- fixed macOS opener with local loopback URL
	case "windows":
		cmd = exec.Command(`C:\Windows\System32\rundll32.exe`, "url.dll,FileProtocolHandler", rawURL) // #nosec G204,G702 -- fixed Windows opener with local loopback URL
	default:
		cmd = exec.Command("/usr/bin/xdg-open", rawURL) // #nosec G204,G702 -- fixed Linux opener with local loopback URL
	}
	if err := cmd.Start(); err == nil {
		go func() { _ = cmd.Wait() }()
	}
}
