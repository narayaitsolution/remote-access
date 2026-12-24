package rdesk

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// xrandr (part of every X11 desktop) also takes care of the size of the whole
// screen and of the other monitors.
func xrandr(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "xrandr", args...).Output()
	return string(out), err
}

var (
	xrOutput = regexp.MustCompile(`^(\S+) connected (?:primary )?(\d+)x(\d+)\+(\d+)\+(\d+)`)
	xrMode   = regexp.MustCompile(`^\s+(\d+)x(\d+)\s+(.*)$`)
	xrRate   = regexp.MustCompile(`([\d.]+)\s*\*`)
)

// parseXrandr finds the output that shows d, the name of its mode with the
// wanted size, and its present mode and refresh rate.
func parseXrandr(s string, d Display, w, h int) (output, mode, nowMode, nowRate string) {
	n := func(s string) int { v, _ := strconv.Atoi(s); return v }
	for _, l := range strings.Split(s, "\n") {
		if m := xrMode.FindStringSubmatch(l); m != nil {
			if output == "" {
				continue
			}
			if closeTo(n(m[1]), w) && closeTo(n(m[2]), h) && mode == "" {
				mode = m[1] + "x" + m[2]
			}
			if r := xrRate.FindStringSubmatch(m[3]); r != nil {
				nowMode, nowRate = m[1]+"x"+m[2], r[1]
			}
			continue
		}
		if output != "" && !strings.HasPrefix(l, " ") && !strings.HasPrefix(l, "\t") {
			return // the next output
		}
		if m := xrOutput.FindStringSubmatch(l); m != nil && (Display{n(m[4]), n(m[5]), n(m[2]), n(m[3])}) == d {
			output = m[1]
		}
	}
	return
}

func (x *x11) Resize(d Display, w, h int) (func(), error) {
	s, err := xrandr("--query")
	if err != nil {
		return nil, err
	}
	out, mode, nowMode, nowRate := parseXrandr(s, d, w, h)
	if out == "" || mode == "" || nowMode == "" {
		return nil, errNoMode
	}
	back := func() { xrandr("--output", out, "--mode", nowMode, "--rate", nowRate) }
	if _, err := xrandr("--output", out, "--mode", mode); err != nil {
		back()
		return nil, fmt.Errorf("xrandr: %w", err)
	}
	return back, nil
}
