package app

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// promptSudo asks for a sudo password on the controlling terminal. The
// password is read without echo and only lives in process memory (D-26).
func promptSudo(in *os.File, out io.Writer, nodes []string) (string, bool, error) {
	if len(nodes) == 0 {
		return "", false, errors.New("no node needs a sudo password")
	}
	if len(nodes) == 1 {
		fmt.Fprintf(out, "sudo password for %s: ", nodes[0])
	} else {
		fmt.Fprintf(out, "sudo password for %s (shared by %d nodes): ", nodes[0], len(nodes))
	}
	pw, err := term.ReadPassword(int(in.Fd()))
	fmt.Fprintln(out)
	if err != nil {
		return "", false, fmt.Errorf("read password: %w", err)
	}
	if len(pw) == 0 {
		return "", false, errors.New("empty password")
	}
	reuse := false
	if len(nodes) > 1 {
		fmt.Fprintf(out, "Reuse this password for all %d nodes? [Y/n]: ", len(nodes))
		line, rerr := bufio.NewReader(in).ReadString('\n')
		if rerr != nil && line == "" {
			return "", false, fmt.Errorf("read answer: %w", rerr)
		}
		line = strings.ToLower(strings.TrimSpace(line))
		reuse = line == "" || line == "y" || line == "yes"
	}
	return string(pw), reuse, nil
}
