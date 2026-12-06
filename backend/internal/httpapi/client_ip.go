package httpapi

import (
	"net"
	"net/netip"
	"strings"

	"github.com/gin-gonic/gin"
)

// localProxyPeers are the only direct peers allowed to supply a visitor address:
// loopback and the private ranges Docker uses for the published-port gateway.
// Production publishes 8085 on 127.0.0.1, so remote hosts cannot reach these.
var localProxyPeers = []netip.Prefix{
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("fc00::/7"),
}

// clientIP returns Cloudflare's CF-Connecting-IP when the request reached Urestic
// through the local reverse proxy, otherwise the TCP peer. It never trusts
// X-Forwarded-For, which a client can prepend arbitrary values to.
func clientIP(c *gin.Context) string {
	peer := peerAddr(c)
	if !peer.IsValid() {
		host, _, err := net.SplitHostPort(strings.TrimSpace(c.Request.RemoteAddr))
		if err != nil {
			host = strings.TrimSpace(c.Request.RemoteAddr)
		}
		return host
	}
	if trustedProxyPeer(peer) {
		if visitor, err := netip.ParseAddr(strings.TrimSpace(c.GetHeader("CF-Connecting-IP"))); err == nil {
			return visitor.Unmap().String()
		}
	}
	return peer.String()
}

// peerAddr is the TCP peer address; invalid when RemoteAddr is unparsable.
func peerAddr(c *gin.Context) netip.Addr {
	host, _, err := net.SplitHostPort(strings.TrimSpace(c.Request.RemoteAddr))
	if err != nil {
		host = strings.TrimSpace(c.Request.RemoteAddr)
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return peer.Unmap()
}

func trustedProxyPeer(peer netip.Addr) bool {
	if !peer.IsValid() {
		return false
	}
	for _, prefix := range localProxyPeers {
		if prefix.Contains(peer) {
			return true
		}
	}
	return false
}
