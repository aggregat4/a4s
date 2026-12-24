package publichttp

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOnlyPublicAddressesAreAllowed(t *testing.T) {
	own := []netip.Addr{netip.MustParseAddr("88.198.0.1"), netip.MustParseAddr("2a01:4f8::1")}
	for address, allowed := range map[string]bool{
		"93.184.215.14:80":                    true,
		"93.184.215.14:8080":                  true,
		"[2606:2800:21f:cb07:6820:80da::]:80": true,

		"127.0.0.1:80":               false,
		"127.8.9.1:80":               false,
		"[::1]:80":                   false,
		"0.0.0.0:80":                 false,
		"0.1.2.3:80":                 false,
		"[::]:80":                    false,
		"10.1.2.3:80":                false,
		"172.16.0.1:80":              false,
		"192.168.1.1:80":             false,
		"100.64.0.1:80":              false, // carrier-grade NAT, also used by VPNs
		"169.254.169.254:80":         false, // cloud metadata
		"198.18.0.1:80":              false,
		"224.0.0.1:80":               false,
		"240.0.0.1:80":               false,
		"255.255.255.255:80":         false,
		"[fd00::1]:80":               false,
		"[fe80::1]:80":               false,
		"[fe80::1%eth0]:80":          false,
		"[ff02::1]:80":               false,
		"[::ffff:127.0.0.1]:80":      false, // IPv4 addresses inside IPv6 ones
		"[::ffff:10.1.2.3]:80":       false,
		"[::127.0.0.1]:80":           false,
		"[64:ff9b::7f00:1]:80":       false,
		"[2002:7f00:1::]:80":         false,
		"[2001:0:7f00:1::7f00:1]:80": false,
		"[::ffff:93.184.215.14]:80":  true,

		// The machine's own public address: its web server, but not the
		// services that a firewall hides from everybody else.
		"88.198.0.1:80":            true,
		"88.198.0.1:443":           true,
		"88.198.0.1:9086":          false,
		"[::ffff:88.198.0.1]:1301": false,
		"[2a01:4f8::1]:443":        true,
		"[2a01:4f8::1]:9086":       false,
	} {
		err := check(address, own)
		if allowed {
			assert.NoError(t, err, address)
		} else {
			assert.ErrorContains(t, err, "not a public address", address)
		}
	}
}

func TestClientDoesNotReachLocalServers(t *testing.T) {
	var requests atomic.Int32
	local := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer local.Close()

	// A proxy would connect in the client's place, so it is not used.
	t.Setenv("HTTP_PROXY", local.URL)

	client := NewClient(5 * time.Second)
	for _, address := range []string{local.URL, strings.Replace(local.URL, "127.0.0.1", "localhost", 1)} {
		_, err := client.Get(address)
		require.ErrorContains(t, err, "not a public address")
	}
	assert.Zero(t, requests.Load())
}
