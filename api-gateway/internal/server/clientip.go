package server

import (
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// ClientIP takes the client's address of a request, as TRUST_PROXY says to.
type ClientIP func(r *http.Request) string

// Named sets of addresses TRUST_PROXY may list, as in Express and Fastify.
var namedRanges = map[string][]string{
	"loopback":    {"127.0.0.1/8", "::1/128"},
	"linklocal":   {"169.254.0.0/16", "fe80::/10"},
	"uniquelocal": {"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7"},
}

// TrustProxy reads TRUST_PROXY: which proxies to believe about the client's address (X-Forwarded-For). Unset or
// "false": none (the client is the peer); "true": all (the leftmost address); a number: that many hops (1: the address
// the nearest proxy appended); otherwise a comma-separated list of proxy addresses, CIDRs or the names loopback,
// linklocal and uniquelocal. Rate limits are per client address, so behind a load balancer this must be set, or every
// client shares the proxy's limits; and only to proxies that set the header, or clients can pick their own address.
func TrustProxy(value string) ClientIP {
	value = strings.TrimSpace(value)

	switch value {
	case "", "false":
		return peer
	case "true":
		return func(r *http.Request) string { return walk(r, func(string, int) bool { return true }) }
	}

	if hops, err := strconv.Atoi(value); err == nil && hops >= 0 {
		return func(r *http.Request) string { return walk(r, func(_ string, hop int) bool { return hop < hops }) }
	}

	var prefixes []netip.Prefix

	for entry := range strings.SplitSeq(value, ",") {
		entry = strings.TrimSpace(entry)

		entries := namedRanges[entry]
		if entries == nil {
			entries = []string{entry}
		}

		for _, e := range entries {
			if prefix, err := netip.ParsePrefix(e); err == nil {
				prefixes = append(prefixes, prefix.Masked())
			} else if addr, err := netip.ParseAddr(e); err == nil {
				prefixes = append(prefixes, netip.PrefixFrom(addr.Unmap(), addr.Unmap().BitLen()))
			}
		}
	}

	return func(r *http.Request) string {
		return walk(r, func(address string, _ int) bool {
			addr, err := netip.ParseAddr(address)
			if err != nil {
				return false
			}

			addr = addr.Unmap()

			for _, prefix := range prefixes {
				if prefix.Contains(addr) {
					return true
				}
			}

			return false
		})
	}
}

// The address of the peer, without its port.
func peer(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}

	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Unmap().String()
	}

	return host
}

// Walks the addresses from the peer (hop 0) back through X-Forwarded-For while trust says the address at that hop is
// a proxy, and returns the first one that is not, or the farthest.
func walk(r *http.Request, trust func(address string, hop int) bool) string {
	addresses := []string{peer(r)}

	forwarded := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for _, hop := range slices.Backward(forwarded) {
		if address := strings.TrimSpace(hop); address != "" {
			addresses = append(addresses, address)
		}
	}

	for hop, address := range addresses[:len(addresses)-1] {
		if !trust(address, hop) {
			return address
		}
	}

	return addresses[len(addresses)-1]
}
