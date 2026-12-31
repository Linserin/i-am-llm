package main

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// fetchedMsg is delivered to the TUI when a fetch finishes.
type fetchedMsg struct {
	addr string
	body string
	err  error
}

// fetch retrieves llms.txt in the background, and also accepts local file paths for testing.
func fetch(addr string) tea.Msg {
	slog.Debug("fetching", "addr", addr)

	var body []byte
	if data, err := os.ReadFile(addr); err == nil {
		return fetchedMsg{addr: addr, body: string(data)}
	}

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get(addr)
	if err != nil {
		return fetchedMsg{addr: addr, err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fetchedMsg{addr: addr, err: fmt.Errorf("HTTP %s", resp.Status)}
	}
	body, err = io.ReadAll(resp.Body)
	if err != nil {
		return fetchedMsg{addr: addr, err: err}
	}
	return fetchedMsg{addr: addr, body: string(body)}
}

func main() {
	// The TUI owns stdout, so logs go to stderr to keep the screen clean.
	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	slog.SetDefault(logger)

	addr := "https://notes.linserin.work/llms.txt"
	if len(os.Args) > 1 {
		addr = os.Args[1]
	}

	p := tea.NewProgram(newModel(addr), tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		slog.Error("program exit", "err", err)
		os.Exit(1)
	}
}
