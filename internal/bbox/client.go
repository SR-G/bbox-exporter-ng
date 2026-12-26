package bbox

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	API_PREFIX        = "/api/v1"
	API_VERSION       = "v1"
	MAX_RESPONSE_SIZE = 4 << 20
	USER_AGENT        = "bbox-exporter-ng"
)

var (
	ErrUnauthorized = errors.New("Bbox API authorization failed")
)

type ClientConfig struct {
	BaseURL        string
	Password       string
	DialIP         string
	TLSInsecure    bool
	RequestTimeout time.Duration
}

type Client struct {
	baseURL  *url.URL
	password string
	http     *http.Client
	timeout  time.Duration

	authMu        sync.Mutex
	authenticated bool
	authVersion   uint64
}

type Endpoint struct {
	Name string
	Path string
}

type EndpointStatus struct {
	Name            string  `json:"name"`
	Up              bool    `json:"up"`
	DurationSeconds float64 `json:"duration_seconds"`
	Error           string  `json:"error,omitempty"`
}

type Capture struct {
	Responses map[string]json.RawMessage
	Endpoints []EndpointStatus
}

var METRIC_ENDPOINTS = []Endpoint{
	{Name: "iptv", Path: "/iptv"},
	{Name: "iptv_diags", Path: "/iptv/diags"},
	{Name: "wan_ip", Path: "/wan/ip"},
	{Name: "wan_ip_stats", Path: "/wan/ip/stats"},
	{Name: "wan_ftth_stats", Path: "/wan/ftth/stats"},
	{Name: "wan_diags", Path: "/wan/diags"},
	{Name: "lan_stats", Path: "/lan/stats"},
	{Name: "device", Path: "/device"},
	{Name: "device_cpu", Path: "/device/cpu"},
	{Name: "device_memory", Path: "/device/mem"},
	{Name: "services", Path: "/services"},
	{Name: "hosts", Path: "/hosts"},
	{Name: "wireless", Path: "/wireless"},
	{Name: "wireless_24", Path: "/wireless/24"},
	{Name: "wireless_5", Path: "/wireless/5"},
	{Name: "wireless_6", Path: "/wireless/6"},
	{Name: "wireless_24_stats", Path: "/wireless/24/stats"},
	{Name: "wireless_5_stats", Path: "/wireless/5/stats"},
	{Name: "wireless_6_stats", Path: "/wireless/6/stats"},
	{Name: "dns_stats", Path: "/dns/stats"},
}

// They are not used by current API of old router but are probably exposed by
// newer routers, so let's enforce them
var SAMPLE_ENDPOINTS = append(append([]Endpoint(nil), METRIC_ENDPOINTS...),
	Endpoint{Name: "wireless_7", Path: "/wireless/7"},
	Endpoint{Name: "wireless_7_stats", Path: "/wireless/7/stats"},
)

func NewClient(config ClientConfig) (*Client, error) {
	baseURL, err := url.Parse(config.BaseURL)
	if err != nil || baseURL.Host == "" || (baseURL.Scheme != "http" && baseURL.Scheme != "https") {
		return nil, fmt.Errorf("invalid Bbox URL")
	}
	if config.Password == "" {
		return nil, errors.New("Bbox password is required")
	}
	if config.DialIP != "" && net.ParseIP(config.DialIP) == nil {
		return nil, errors.New("Bbox dial IP must be an IP address")
	}
	if config.RequestTimeout <= 0 {
		config.RequestTimeout = 60 * time.Second
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("create Bbox cookie jar: %w", err)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{
		InsecureSkipVerify: config.TLSInsecure, // #nosec G402 -- explicitly opt-in for local Bbox certificates.
		ServerName:         baseURL.Hostname(),
	}
	if config.DialIP != "" {
		dialer := &net.Dialer{Timeout: config.RequestTimeout, KeepAlive: 30 * time.Second}
		transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			if strings.EqualFold(host, baseURL.Hostname()) {
				address = net.JoinHostPort(config.DialIP, port)
			}
			return dialer.DialContext(ctx, network, address)
		}
	}

	return &Client{
		baseURL:  baseURL,
		password: config.Password,
		http:     &http.Client{Transport: transport, Jar: jar, Timeout: config.RequestTimeout},
		timeout:  config.RequestTimeout,
	}, nil
}

func (c *Client) Capture(ctx context.Context, concurrency int) Capture {
	return c.captureEndpoints(ctx, METRIC_ENDPOINTS, concurrency)
}

func (c *Client) CaptureSamples(ctx context.Context, concurrency int) Capture {
	return c.captureEndpoints(ctx, SAMPLE_ENDPOINTS, concurrency)
}

func (c *Client) captureEndpoints(ctx context.Context, endpoints []Endpoint, concurrency int) Capture {
	if len(endpoints) == 0 {
		return Capture{Responses: make(map[string]json.RawMessage)}
	}
	if concurrency < 1 {
		concurrency = 1
	}
	if concurrency > len(endpoints) {
		concurrency = len(endpoints)
	}

	result := Capture{
		Responses: make(map[string]json.RawMessage, len(endpoints)),
		Endpoints: make([]EndpointStatus, len(endpoints)),
	}
	semaphore := make(chan struct{}, concurrency)
	var waitGroup sync.WaitGroup
	var responseMu sync.Mutex

	for index, endpoint := range endpoints {
		index, endpoint := index, endpoint
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			started := time.Now()
			semaphore <- struct{}{}
			body, err := c.getJSON(ctx, endpoint.Path)
			<-semaphore

			status := EndpointStatus{
				Name:            endpoint.Name,
				DurationSeconds: time.Since(started).Seconds(),
				Up:              err == nil,
			}
			if err != nil {
				status.Error = safeError(err)
			}
			responseMu.Lock()
			result.Endpoints[index] = status
			if err == nil {
				result.Responses[endpoint.Name] = body
			}
			responseMu.Unlock()
		}()
	}
	waitGroup.Wait()
	return result
}

func (c *Client) FetchJSON(ctx context.Context, path string) (json.RawMessage, error) {
	if !strings.HasPrefix(path, "/") || strings.Contains(path, "?") || strings.Contains(path, "#") {
		return nil, errors.New("Bbox API path must be an absolute path without query or fragment")
	}
	return c.getJSON(ctx, path)
}

func (c *Client) getJSON(ctx context.Context, path string) (json.RawMessage, error) {
	for attempt := 0; attempt < 2; attempt++ {
		if err := c.ensureAuthenticated(ctx); err != nil {
			return nil, err
		}
		c.authMu.Lock()
		authVersion := c.authVersion
		c.authMu.Unlock()

		requestURL := *c.baseURL
		requestURL.Path = strings.TrimRight(requestURL.Path, "/") + API_PREFIX + path
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL.String(), nil)
		if err != nil {
			return nil, fmt.Errorf("create Bbox request: %w", err)
		}
		request.Header.Set("Accept", "application/json")
		request.Header.Set("Cache-Control", "no-cache")
		request.Header.Set("User-Agent", USER_AGENT)

		response, err := c.http.Do(request)
		if err != nil {
			return nil, fmt.Errorf("Bbox request failed: %w", err)
		}
		body, readErr := readBounded(response.Body, MAX_RESPONSE_SIZE)
		closeErr := response.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("read Bbox response: %w", readErr)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("close Bbox response: %w", closeErr)
		}
		if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
			if attempt == 0 {
				if err := c.refreshAuthentication(ctx, authVersion); err != nil {
					return nil, err
				}
				continue
			}
			return nil, ErrUnauthorized
		}
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return nil, fmt.Errorf("Bbox endpoint returned HTTP %d", response.StatusCode)
		}
		if !json.Valid(body) {
			return nil, errors.New("Bbox endpoint returned invalid JSON")
		}
		return json.RawMessage(body), nil
	}
	return nil, ErrUnauthorized
}

func (c *Client) ensureAuthenticated(ctx context.Context) error {
	c.authMu.Lock()
	defer c.authMu.Unlock()
	if c.authenticated {
		return nil
	}
	return c.loginLocked(ctx)
}

func (c *Client) refreshAuthentication(ctx context.Context, observedVersion uint64) error {
	c.authMu.Lock()
	defer c.authMu.Unlock()
	if c.authenticated && c.authVersion != observedVersion {
		return nil
	}
	c.authenticated = false
	return c.loginLocked(ctx)
}

func (c *Client) loginLocked(ctx context.Context) error {
	form := url.Values{
		"password": {c.password},
		"remember": {"1"},
	}
	requestURL := *c.baseURL
	requestURL.Path = strings.TrimRight(requestURL.Path, "/") + API_PREFIX + "/login"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, requestURL.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("create Bbox login request: %w", err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", USER_AGENT)

	response, err := c.http.Do(request)
	if err != nil {
		return fmt.Errorf("Bbox login request failed: %w", err)
	}
	_, readErr := readBounded(response.Body, MAX_RESPONSE_SIZE)
	closeErr := response.Body.Close()
	if readErr != nil {
		return fmt.Errorf("read Bbox login response: %w", readErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close Bbox login response: %w", closeErr)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("Bbox login returned HTTP %d", response.StatusCode)
	}
	c.authenticated = true
	c.authVersion++
	return nil
}

func readBounded(reader io.Reader, limit int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("response exceeds %s bytes", strconv.FormatInt(limit, 10))
	}
	return bytes.TrimSpace(body), nil
}

func safeError(err error) string {
	if errors.Is(err, ErrUnauthorized) {
		return ErrUnauthorized.Error()
	}
	return err.Error()
}

func (c *Client) Close() {
	if transport, ok := c.http.Transport.(*http.Transport); ok {
		transport.CloseIdleConnections()
	}
}
