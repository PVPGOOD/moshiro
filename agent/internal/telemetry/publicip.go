package telemetry

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	defaultIPv4LookupURL = "https://4.qwq.lu"
	defaultIPv6LookupURL = "https://6.qwq.lu"
	publicIPRefreshTTL   = 1 * time.Minute
	publicIPRetryTTL     = 30 * time.Second
)

type publicIPCache struct {
	mu           sync.Mutex
	ipv4         string
	ipv6         string
	lastRefresh  time.Time
	refreshing   bool
	v4Endpoint   string
	v6Endpoint   string
	forceNetwork bool
}

func newPublicIPCache() *publicIPCache {
	c := &publicIPCache{
		v4Endpoint:   defaultIPv4LookupURL,
		v6Endpoint:   defaultIPv6LookupURL,
		forceNetwork: true,
	}
	// Trigger a non-blocking initial lookup so early heartbeats get real egress IPs quickly.
	c.triggerRefresh()
	return c
}

func (c *publicIPCache) Get() (v4, v6 string) {
	c.mu.Lock()
	v4, v6 = c.ipv4, c.ipv6
	ttl := publicIPRefreshTTL
	if v4 == "" && v6 == "" {
		ttl = publicIPRetryTTL
	}
	needRefresh := !c.refreshing && (c.lastRefresh.IsZero() || time.Since(c.lastRefresh) >= ttl)
	c.mu.Unlock()

	if needRefresh {
		c.triggerRefresh()
	}

	// Fallback to global non-private interface addresses while remote lookup is in flight or unavailable.
	if v4 == "" || v6 == "" {
		ifV4, ifV6 := detectGlobalInterfaceIPs()
		if v4 == "" {
			v4 = ifV4
		}
		if v6 == "" {
			v6 = ifV6
		}
	}
	return v4, v6
}

func (c *publicIPCache) triggerRefresh() {
	c.mu.Lock()
	if c.refreshing {
		c.mu.Unlock()
		return
	}
	c.refreshing = true
	v4URL := c.v4Endpoint
	v6URL := c.v6Endpoint
	forceNet := c.forceNetwork
	c.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()

		var wg sync.WaitGroup
		var gotV4, gotV6 string
		wg.Add(2)
		go func() {
			defer wg.Done()
			netName := "tcp4"
			if !forceNet {
				netName = "tcp"
			}
			gotV4 = fetchPublicIP(ctx, v4URL, netName, false)
		}()
		go func() {
			defer wg.Done()
			netName := "tcp6"
			if !forceNet {
				netName = "tcp"
			}
			gotV6 = fetchPublicIP(ctx, v6URL, netName, true)
		}()
		wg.Wait()

		c.mu.Lock()
		if gotV4 != "" {
			c.ipv4 = gotV4
		}
		if gotV6 != "" {
			c.ipv6 = gotV6
		}
		c.lastRefresh = time.Now()
		c.refreshing = false
		c.mu.Unlock()
	}()
}

func fetchPublicIP(ctx context.Context, endpoint, dialNetwork string, wantV6 bool) string {
	if strings.TrimSpace(endpoint) == "" {
		return ""
	}
	dialer := &net.Dialer{Timeout: 2500 * time.Millisecond}
	tr := &http.Transport{
		DialContext: func(dctx context.Context, _, addr string) (net.Conn, error) {
			return dialer.DialContext(dctx, dialNetwork, addr)
		},
		DisableKeepAlives: true,
	}
	defer tr.CloseIdleConnections()

	client := &http.Client{Transport: tr, Timeout: 3 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 128))
	if err != nil {
		return ""
	}
	candidate := strings.TrimSpace(string(body))
	if idx := strings.IndexAny(candidate, "\r\n \t"); idx >= 0 {
		candidate = candidate[:idx]
	}
	ip := net.ParseIP(candidate)
	if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
		return ""
	}
	if wantV6 {
		if ip.To4() != nil {
			return ""
		}
		return ip.String()
	}
	if ip.To4() == nil {
		return ""
	}
	return ip.To4().String()
}

func detectGlobalInterfaceIPs() (v4, v6 string) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return "", ""
	}
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok || ipNet.IP == nil || ipNet.IP.IsLoopback() || ipNet.IP.IsLinkLocalUnicast() || ipNet.IP.IsLinkLocalMulticast() || ipNet.IP.IsUnspecified() {
			continue
		}
		if ipNet.IP.IsPrivate() {
			continue
		}
		if ip4 := ipNet.IP.To4(); ip4 != nil {
			// Skip CGNAT 100.64.0.0/10
			if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
				continue
			}
			if v4 == "" {
				v4 = ip4.String()
			}
		} else if v6 == "" {
			v6 = ipNet.IP.String()
		}
	}
	return v4, v6
}
