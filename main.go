package main

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelDebug, // Level 为 Debug
	}))
	slog.SetDefault(logger)

	// Define and input
	var txtAddr string
	fmt.Scanf("%s", txtAddr)
	if txtAddr == "" {
		slog.Warn("Have not input content")
		txtAddr = "https://notes.linserin.work/llms.txt"
	}
	slog.Debug("Fetching llms.txt", "address", txtAddr)
	resp, err := http.Get(txtAddr)
	if err != nil {
		slog.Error("An error occurred when trying to fetch llms.txt", "err", err)
		return
	}
	if resp.StatusCode != http.StatusOK {
		slog.Error("An error occurred when trying to fetch llms.txt", "err", "resp.StatusCode != http.StatusOK")
		return
	}
	defer resp.Body.Close()
	content, err := io.ReadAll(resp.Body)
	if err != nil {
		slog.Error("An error occurred", "err", err)
		return
	}

}
