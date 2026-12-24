package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"time"

	"moshiro/internal/buildinfo"
)

func main() {
	backend := flag.String("backend", "http://127.0.0.1:8080", "backend base URL")
	flag.Parse()

	fmt.Printf("moshiro-agent %s\n", buildinfo.String())
	client := &http.Client{Timeout: 5 * time.Second}
	if err := checkBackend(client, *backend); err != nil {
		log.Fatal(err)
	}
	fmt.Println("Backend OK")
}

func checkBackend(client *http.Client, backend string) error {
	endpoint, err := url.JoinPath(backend, "api", "healthz")
	if err != nil {
		return fmt.Errorf("invalid backend URL: %w", err)
	}
	response, err := client.Get(endpoint)
	if err != nil {
		return fmt.Errorf("backend health check: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("backend health check: HTTP %d", response.StatusCode)
	}
	var health struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1024)).Decode(&health); err != nil {
		return fmt.Errorf("invalid backend health response: %w", err)
	}
	if health.Status != "ok" {
		return fmt.Errorf("backend health status: %q", health.Status)
	}
	return nil
}
