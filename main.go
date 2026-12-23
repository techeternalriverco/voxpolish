package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

//go:embed defaults/config.json
var defaults []byte

//go:embed defaults/prompt.md
var defaultPrompt string

type config struct {
	Endpoint    string  `json:"endpoint"`
	Model       string  `json:"model"`
	Timeout     int     `json:"timeout_ms"`
	Temperature float64 `json:"temperature"`
	Pre         string  `json:"pre_convert"`
	Post        string  `json:"post_convert"`
}

func load(path string, explicit bool) (config, error) {
	var c config
	if err := json.Unmarshal(defaults, &c); err != nil {
		return c, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && !explicit {
		return c, nil
	}
	if err != nil || !json.Valid(data) {
		return c, errors.New("cannot read valid config JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&c) != nil || c.Timeout <= 0 || c.Timeout > 60000 || c.Temperature < 0 || c.Temperature > 2 || strings.TrimSpace(c.Model) == "" {
		return c, errors.New("invalid config settings")
	}
	return c, nil
}

func credential(dir string) (string, error) {
	if k := strings.TrimSpace(os.Getenv("OPENROUTER_API_KEY")); k != "" {
		return k, nil
	}
	path := filepath.Join(dir, "api-key")
	info, err := os.Stat(path)
	if err != nil {
		return "", errors.New("no API key; set OPENROUTER_API_KEY or create api-key")
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return "", errors.New("api-key must be a private file (chmod 600)")
	}
	b, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(b)) == "" {
		return "", errors.New("empty or unreadable api-key")
	}
	return strings.TrimSpace(string(b)), nil
}

func convert(text, profile string) (string, error) {
	cmd := exec.Command("opencc", "-c", profile)
	cmd.Env = []string{"LANG=C.UTF-8"}
	cmd.Stdin = strings.NewReader(text)
	out, err := cmd.Output()
	if err != nil || len(bytes.TrimSpace(out)) == 0 {
		return text, errors.New("OpenCC conversion failed")
	}
	return string(out), nil
}

func endpointOK(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"))
}

func polish(c config, key, prompt, text string) (string, error) {
	if !endpointOK(c.Endpoint) {
		return "", errors.New("use HTTPS or local HTTP endpoint")
	}
	payload, err := json.Marshal(map[string]any{
		"model": c.Model, "temperature": c.Temperature, "stream": false,
		"messages": []map[string]string{{"role": "system", "content": prompt}, {"role": "user", "content": text}},
	})
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(c.Timeout)*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", errors.New("invalid endpoint")
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return "", errors.New("request failed or timed out")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("API returned HTTP %d", resp.StatusCode)
	}
	var result struct {
		Choices []struct {
			Finish  string `json:"finish_reason"`
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil || json.Unmarshal(data, &result) != nil || len(result.Choices) == 0 || result.Choices[0].Finish != "stop" {
		return "", errors.New("invalid or incomplete API response")
	}
	out := strings.TrimSpace(result.Choices[0].Message.Content)
	if out == "" || strings.IndexFunc(out, func(r rune) bool { return r < 32 && r != '\n' && r != '\t' && r != '\r' }) >= 0 || utf8.RuneCountInString(out) > 3*utf8.RuneCountInString(text)+32 {
		return "", errors.New("unexpected edited text")
	}
	return out, nil
}

// Every failed stage returns usable text, never a diagnostic on stdout.
func run(text, path string, explicit, offline bool) (string, error) {
	if strings.TrimSpace(text) == "" {
		return text, nil
	}
	c, err := load(path, explicit)
	if err != nil {
		return text, err
	}
	local, err := convert(text, c.Pre)
	if err != nil || offline {
		return local, err
	}
	dir := filepath.Dir(path)
	key, err := credential(dir)
	if err != nil {
		return local, err
	}
	prompt := defaultPrompt
	b, err := os.ReadFile(filepath.Join(dir, "prompt.md"))
	if err == nil {
		prompt = string(b)
	} else if !errors.Is(err, os.ErrNotExist) {
		return local, errors.New("cannot read prompt.md")
	}
	if strings.TrimSpace(prompt) == "" {
		return local, errors.New("empty prompt.md")
	}
	edited, err := polish(c, key, prompt, local)
	if err != nil {
		return local, err
	}
	out, err := convert(edited, c.Post)
	if err != nil {
		return local, err
	}
	return out, nil
}

func main() {
	path := flag.String("config", "", "config JSON path (default: $XDG_CONFIG_HOME/voxpolish/config.json)")
	offline := flag.Bool("offline", false, "only run local pre-conversion; never contact an API")
	flag.Parse()
	input, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "voxpolish: cannot read stdin")
		os.Exit(1)
	}
	explicit := *path != ""
	if !explicit {
		dir, e := os.UserConfigDir()
		if e != nil {
			fmt.Print(string(input))
			return
		}
		*path = filepath.Join(dir, "voxpolish", "config.json")
	}
	out, err := run(string(input), *path, explicit, *offline)
	if err != nil {
		fmt.Fprintln(os.Stderr, "voxpolish: using fallback:", err)
	}
	fmt.Print(out)
}
