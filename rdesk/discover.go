package rdesk

import (
	"encoding/json"
	"net"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

const discoverQuery = "RemoteTerminal desktop?"

// Found is a host that answered a search on the local network.
type Found struct {
	Name string `json:"name"`
	OS   string `json:"os"`
	Host string `json:"host"`
	Port int    `json:"port"`
}

func (h *Host) answerDiscovery() {
	pc, err := net.ListenPacket("udp4", ":"+strconv.Itoa(DefaultPort))
	if err != nil {
		return
	}
	h.disco = pc
	reply, _ := json.Marshal(Found{Name: h.cfg.Name, OS: runtime.GOOS, Port: h.Port()})
	go func() {
		buf := make([]byte, 256)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				if strings.Contains(err.Error(), "closed") {
					return
				}
				time.Sleep(20 * time.Millisecond) // e.g. "port unreachable" on Windows
				continue
			}
			if string(buf[:n]) == discoverQuery && isLAN(ipOf(from)) {
				pc.WriteTo(reply, from)
			}
		}
	}()
}

// Discover asks the local network for hosts and collects answers for wait.
func Discover(wait time.Duration) ([]Found, error) {
	pc, err := net.ListenPacket("udp4", ":0")
	if err != nil {
		return nil, err
	}
	defer pc.Close()
	own := map[string]bool{}
	targets := []net.IP{net.IPv4bcast}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.To4() == nil {
			continue
		}
		own[n.IP.String()] = true
		if ones, _ := n.Mask.Size(); n.IP.IsLoopback() || ones >= 31 {
			continue
		}
		ip, bc := n.IP.To4(), make(net.IP, 4)
		for i := range bc {
			bc[i] = ip[i] | ^n.Mask[len(n.Mask)-4+i]
		}
		targets = append(targets, bc)
	}
	for _, t := range targets {
		pc.WriteTo([]byte(discoverQuery), &net.UDPAddr{IP: t, Port: DefaultPort})
	}
	pc.SetReadDeadline(time.Now().Add(wait))
	seen, out := map[string]bool{}, []Found{}
	buf := make([]byte, 2048)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				break
			}
			if strings.Contains(err.Error(), "closed") {
				break
			}
			continue
		}
		var f Found
		ip := ipOf(from)
		if json.Unmarshal(buf[:n], &f) != nil || f.Port < 1 || f.Port > 65535 || !isLAN(ip) || own[ip.String()] {
			continue
		}
		f.Host = ip.String()
		if !seen[f.Host] {
			seen[f.Host] = true
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

// LocalAddrs lists the addresses other computers can use for this one.
func LocalAddrs() []string {
	out := []string{}
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && isLAN(n.IP) && !n.IP.IsLinkLocalUnicast() {
				out = append(out, n.IP.String())
			}
		}
	}
	return out
}

// slashPath turns a local path into the form used over SFTP ("/C:/Users/me").
func slashPath(p string) string {
	p = filepath.ToSlash(p)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return p
}
