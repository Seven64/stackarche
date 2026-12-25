// Package docker is a small client for the Docker Engine API. It keeps container
// settings as raw JSON so that fields unknown to StackArche survive a restore.
package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// maxAPI is the newest API version this client was written against.
const maxAPI = "1.51"

// Client talks to one Docker Engine.
type Client struct {
	http *http.Client
	base string

	mu  sync.Mutex
	ver string
}

// APIError is an error answer of the engine.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return e.Message }

// IsNotFound reports whether err is a 404 of the engine.
func IsNotFound(err error) bool {
	var a *APIError
	return errors.As(err, &a) && a.Status == http.StatusNotFound
}

// New creates a client for unix:///path or tcp://host:port.
func New(host string) (*Client, error) {
	if host == "" {
		host = "unix:///var/run/docker.sock"
	}
	scheme, addr, ok := strings.Cut(host, "://")
	if !ok {
		return nil, fmt.Errorf("invalid docker host %q", host)
	}
	tr := &http.Transport{MaxIdleConns: 8, IdleConnTimeout: 30 * time.Second, DisableCompression: true}
	c := &Client{http: &http.Client{Transport: tr}}
	switch scheme {
	case "unix":
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", addr)
		}
		c.base = "http://docker"
	case "tcp", "http":
		c.base = "http://" + addr
	default:
		return nil, fmt.Errorf("unsupported docker host %q", host)
	}
	return c, nil
}

func older(a, b string) bool {
	parse := func(s string) (int, int) {
		x, y, _ := strings.Cut(s, ".")
		major, _ := strconv.Atoi(x)
		minor, _ := strconv.Atoi(y)
		return major, minor
	}
	a1, a2 := parse(a)
	b1, b2 := parse(b)
	return a1 < b1 || (a1 == b1 && a2 < b2)
}

// APIVersion negotiates the version once: the engine's, capped at maxAPI.
func (c *Client) APIVersion(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ver != "" {
		return c.ver, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/_ping", nil)
	if err != nil {
		return "", err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("docker is not reachable: %w", err)
	}
	defer res.Body.Close()
	v := res.Header.Get("Api-Version")
	if v == "" {
		return "", fmt.Errorf("docker did not report an API version (status %d)", res.StatusCode)
	}
	if older(maxAPI, v) {
		v = maxAPI
	}
	c.ver = v
	return v, nil
}

// request sends a call and returns the open response for any 2xx/304 status.
func (c *Client) request(ctx context.Context, method, path string, q url.Values, body io.Reader, contentType string) (*http.Response, error) {
	ver, err := c.APIVersion(ctx)
	if err != nil {
		return nil, err
	}
	u := c.base + "/v" + ver + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 400 {
		defer res.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		var m struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(raw, &m) != nil || m.Message == "" {
			m.Message = strings.TrimSpace(string(raw))
		}
		if m.Message == "" {
			m.Message = res.Status
		}
		return nil, &APIError{Status: res.StatusCode, Message: m.Message}
	}
	return res, nil
}

// call sends JSON and decodes a JSON answer into out (when out is not nil).
func (c *Client) call(ctx context.Context, method, path string, q url.Values, in, out any) error {
	var body io.Reader
	ct := ""
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body, ct = bytes.NewReader(raw), "application/json"
	}
	res, err := c.request(ctx, method, path, q, body, ct)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if out == nil {
		_, err = io.Copy(io.Discard, res.Body)
		return err
	}
	return json.NewDecoder(res.Body).Decode(out)
}
