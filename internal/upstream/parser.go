package upstream

import (
	"net"
	"strconv"
	"strings"
)

type Proxy struct{ Host, Port, User, Pass string }

func Parse(raw string) []Proxy {
	var out []Proxy
	seen := map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		p := strings.SplitN(line, ":", 4)
		if len(p) != 4 || net.ParseIP(p[0]) == nil {
			continue
		}
		n, e := strconv.Atoi(p[1])
		if e != nil || n < 1 || n > 65535 || p[2] == "" || p[3] == "" {
			continue
		}
		k := p[0] + ":" + p[1]
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, Proxy{p[0], p[1], p[2], p[3]})
	}
	return out
}
