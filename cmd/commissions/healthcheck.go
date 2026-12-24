package main

import (
	"fmt"
	stdhttp "net/http"
	"time"
)

func runHealthcheck(port int) error {
	return runHealthcheckURL(fmt.Sprintf("http://127.0.0.1:%d/readyz", port))
}

func runHealthcheckURL(url string) error {
	client := &stdhttp.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != stdhttp.StatusOK {
		return fmt.Errorf("readyz returned status %d", resp.StatusCode)
	}
	return nil
}
