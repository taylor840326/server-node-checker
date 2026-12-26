package plugin

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/node"
)

// ParseEthtoolSpeed extracts the negotiated Speed from `ethtool <nic>`
// output, for example "Speed: 10000Mb/s". "Unknown!" or a missing Speed line
// is invalid.
func ParseEthtoolSpeed(out string) (float64, bool) {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(strings.ToLower(line), "speed:") {
			continue
		}
		v := strings.TrimSpace(line[len("speed:"):])
		lower := strings.ToLower(v)
		if strings.Contains(lower, "unknown") || v == "" {
			return 0, false
		}
		num := v
		for i := 0; i < len(num); i++ {
			if (num[i] < '0' || num[i] > '9') && num[i] != '.' {
				num = num[:i]
				break
			}
		}
		f := 0.0
		if _, err := fmt.Sscanf(strings.TrimSpace(num), "%f", &f); err != nil || f <= 0 {
			return 0, false
		}
		// ethtool reports Mb/s; tolerate Gb/s spellings just in case.
		if strings.Contains(lower, "gb/s") || strings.Contains(lower, "gbps") {
			f *= 1000
		}
		return f, true
	}
	return 0, false
}

// ProbeEthtoolSpeed runs `ethtool <nic>` on the node and returns its
// negotiated speed in Mb/s. When the speed cannot be determined, note
// describes why (including the node/NIC names) and mbps is zero.
func ProbeEthtoolSpeed(ctx context.Context, exec node.Executor, nodeName, nic string, timeout time.Duration) (float64, string) {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	res, err := exec.Run(ctx, []string{"ethtool", nic}, node.RunOptions{Sudo: true, Timeout: timeout})
	if err != nil {
		return 0, fmt.Sprintf("ethtool on %s %s failed: %v", nodeName, nic, err)
	}
	if res.ExitCode != 0 {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = strings.TrimSpace(res.Stdout)
		}
		if msg == "" {
			msg = fmt.Sprintf("exit %d", res.ExitCode)
		}
		return 0, fmt.Sprintf("ethtool on %s %s failed: %s", nodeName, nic, msg)
	}
	if mbps, ok := ParseEthtoolSpeed(res.Stdout); ok {
		return mbps, ""
	}
	return 0, fmt.Sprintf("ethtool: no valid Speed on %s %s", nodeName, nic)
}
