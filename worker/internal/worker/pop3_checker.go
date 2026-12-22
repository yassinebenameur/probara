package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"

	"github.com/yassinebenameur/probara/shared/models"
)

// POP3Checker implements Checker for pop3 monitors: the +OK greeting, CAPA
// (servers without it are tolerated), STLS when asked, USER/PASS when
// credentials are set, QUIT. It never issues STAT, LIST, RETR or DELE, and
// QUIT right after a login leaves the maildrop untouched. The session engine
// is runMailCheck (mail_common.go).
type POP3Checker struct {
	blockPrivateIPs bool
	allowedCIDRs    []*net.IPNet
}

// NewPOP3Checker creates a new POP3 checker.
func NewPOP3Checker(blockPrivateIPs bool, allowedCIDRs []*net.IPNet) *POP3Checker {
	return &POP3Checker{blockPrivateIPs: blockPrivateIPs, allowedCIDRs: allowedCIDRs}
}

// Check performs one POP3 check.
func (c *POP3Checker) Check(ctx context.Context, configRaw json.RawMessage, timeoutSeconds int) CheckResult {
	var config models.POP3MonitorConfig
	if err := json.Unmarshal(configRaw, &config); err != nil {
		errMsg := fmt.Sprintf("failed to unmarshal pop3 config: %v", err)
		return CheckResult{Status: "error", ErrorMessage: &errMsg}
	}
	if err := config.Validate(); err != nil {
		errMsg := err.Error()
		return CheckResult{Status: "error", ErrorMessage: &errMsg}
	}
	return runMailCheck(ctx, models.MonitorTypePOP3, config.MailServerConfig, timeoutSeconds, c.blockPrivateIPs, c.allowedCIDRs, &pop3Protocol{})
}

type pop3Protocol struct {
	// capaKnown is false for a server that answered CAPA with -ERR (RFC
	// 1939 servers predate it): STLS is then attempted rather than assumed
	// missing, and the server's answer decides.
	capaKnown bool
}

// status reads a single-line +OK/-ERR response.
func (p *pop3Protocol) status(s *mailSession, step string) (ok bool, text string, err error) {
	line, err := s.readLine(step)
	if err != nil {
		return false, "", err
	}
	switch {
	case strings.HasPrefix(line, "+OK"):
		return true, strings.TrimSpace(line[len("+OK"):]), nil
	case strings.HasPrefix(line, "-ERR"):
		return false, line, nil
	default:
		return false, "", fmt.Errorf("%s: malformed response %q", step, s.text(line))
	}
}

func (p *pop3Protocol) command(s *mailSession, step, line string) (bool, string, error) {
	if err := s.writeLine(step, line); err != nil {
		return false, "", err
	}
	return p.status(s, step)
}

func (p *pop3Protocol) startTLSVerb() string { return "STLS" }

func (p *pop3Protocol) greeting(s *mailSession, _ *mailMetrics) (string, error) {
	ok, text, err := p.status(s, "greeting")
	if err != nil {
		return "", err
	}
	if !ok {
		return text, fmt.Errorf("greeting: server refused the session: %s", s.text(text))
	}
	return text, nil
}

func (p *pop3Protocol) capabilities(s *mailSession) ([]string, error) {
	ok, _, err := p.command(s, "CAPA", "CAPA")
	if err != nil {
		return nil, err
	}
	p.capaKnown = ok
	if !ok {
		return nil, nil
	}
	var caps []string
	for {
		line, err := s.readLine("CAPA")
		if err != nil {
			return caps, err
		}
		if line == "." {
			return caps, nil
		}
		caps = append(caps, strings.TrimPrefix(line, ".")) // dot-stuffing
	}
}

func (p *pop3Protocol) offersStartTLS(caps []string) bool {
	return !p.capaKnown || hasCapability(caps, "STLS")
}

func (p *pop3Protocol) startTLS(s *mailSession) error {
	ok, text, err := p.command(s, "STLS", "STLS")
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("STLS rejected: %s", s.text(text))
	}
	return nil
}

func (p *pop3Protocol) login(s *mailSession, _ []string, username, password string) (bool, error) {
	ok, text, err := p.command(s, "USER", "USER "+username)
	if err != nil {
		return true, err
	}
	if !ok {
		return true, fmt.Errorf("authentication rejected (USER): %s", s.text(text))
	}
	ok, text, err = p.command(s, "PASS", "PASS "+password)
	if err != nil {
		return true, err
	}
	if !ok {
		return true, fmt.Errorf("authentication rejected: %s", s.text(text))
	}
	return true, nil
}

func (p *pop3Protocol) goodbye(s *mailSession) {
	_, _, _ = p.command(s, "QUIT", "QUIT")
}
