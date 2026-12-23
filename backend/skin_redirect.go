package main

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// IsGlobalUnicast alone includes non-public special-purpose address blocks.
var nonPublicSkinRanges = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("168.63.129.16/32"), // Azure platform address
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

var publicSkinIPv6 = netip.MustParsePrefix("2000::/3")

func publicSkinIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" || (ip.Is6() && !publicSkinIPv6.Contains(ip)) {
		return false
	}
	for _, block := range nonPublicSkinRanges {
		if block.Contains(ip) {
			return false
		}
	}
	return true
}

// Validate the actual socket destination as well as the initial DNS result.
// Do not use an environment proxy: it would resolve the hostname independently.
func checkSkinPeer(_, address string, _ syscall.RawConn) error {
	peer, err := netip.ParseAddrPort(address)
	if err != nil || !publicSkinIP(peer.Addr()) {
		return errSkinDirect
	}
	return nil
}

var publicSkinHTTP = &http.Client{
	Timeout:       skinHTTP.Timeout,
	CheckRedirect: skinHTTP.CheckRedirect,
	Transport: &http.Transport{
		DialContext:     (&net.Dialer{Control: checkSkinPeer}).DialContext,
		IdleConnTimeout: skinHTTP.Timeout,
	},
}

func (s *skinStore) publicLinksOnly() bool {
	return s.Type == "webdav" && slices.Contains(s.Hosts, "*")
}

func (s *skinStore) approvedLink(ctx context.Context, raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return false
	}
	if !s.publicLinksOnly() {
		return slices.ContainsFunc(s.Hosts, func(host string) bool { return strings.EqualFold(host, u.Host) })
	}
	if strings.ContainsAny(u.Host, "%\\") || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return false
		}
	}
	host := u.Hostname()
	if ip, err := netip.ParseAddr(host); err == nil {
		return publicSkinIP(ip)
	}
	// Require a DNS name, not a local search suffix or a browser-specific numeric IP.
	host = strings.TrimSuffix(host, ".")
	dot := strings.LastIndexByte(host, '.')
	if dot <= 0 || dot == len(host)-1 || strings.ContainsAny(host, ":[]") {
		return false
	}
	if _, err := strconv.ParseUint(host[dot+1:], 0, 64); err == nil {
		return false
	}
	return publicSkinHost(ctx, host+".", net.DefaultResolver.LookupNetIP)
}

func publicSkinHost(ctx context.Context, host string, lookup func(context.Context, string, string) ([]netip.Addr, error)) bool {
	ips, err := lookup(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return false
	}
	for _, ip := range ips {
		if !publicSkinIP(ip) {
			return false
		}
	}
	return true
}
