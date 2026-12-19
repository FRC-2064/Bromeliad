package main

import (
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/FRC-2064/Bromeliad/internal/webui"
)

// The front PC needs neither the pit collector nor access to the robot network.
func runPresenter(args []string) error {
	fs := flag.NewFlagSet("bromeliad presenter", flag.ContinueOnError)
	dir := fs.String("dir", "presentations/bandit", "folder containing tour.json and local media")
	port := fs.Int("port", 5807, "loopback HTTP port")
	edit := fs.Bool("edit", false, "enable local editing and media uploads")
	noOpen := fs.Bool("no-open", false, "do not launch a browser")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	root, err := os.OpenRoot(*dir)
	if err != nil {
		return fmt.Errorf("open tour folder (use -dir to select one): %w", err)
	}
	defer root.Close()
	handler, err := webui.PresenterHandler(root, *edit)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		return err
	}
	url := formatDisplayURL(ln.Addr().String()) + "/presenter"
	if *edit {
		url += "/edit"
	}
	slog.Info("starting presenter", "url", url, "dir", *dir)
	if !*noOpen {
		go openBrowser(url)
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	return server.Serve(ln)
}
