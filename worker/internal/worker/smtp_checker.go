package worker

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/yassinebenameur/probara/shared/models"
)

// SMTPChecker implements Checker for smtp monitors: the 220 greeting, EHLO
// (HELO when EHLO is refused), STARTTLS when asked, AUTH PLAIN or LOGIN when
// credentials are set, QUIT. It never issues MAIL, RCPT or DATA. The session
// engine is runMailCheck (mail_common.go).
type SMTPChecker struct {
	blockPrivateIPs bool
	allowedCIDRs    []*net.IPNet
}

// NewSMTPChecker creates a new SMTP checker.
func NewSMTPChecker(blockPrivateIPs bool, allowedCIDRs []*net.IPNet) *SMTPChecker {
	return &SMTPChecker{blockPrivateIPs: blockPrivateIPs, allowedCIDRs: allowedCIDRs}
}

// Check performs one SMTP check.
func (c *SMTPChecker) Check(ctx context.Context, configRaw json.RawMessage, timeoutSeconds int) CheckResult {
	var config models.SMTPMonitorConfig
	if err := json.Unmarshal(configRaw, &config); err != nil {
		errMsg := fmt.Sprintf("failed to unmarshal smtp config: %v", err)
		return CheckResult{Status: "error", ErrorMessage: &errMsg}
	}
	if err := config.Validate(); err != nil {
		errMsg := err.Error()
		return CheckResult{Status: "error", ErrorMessage: &errMsg}
	}
	proto := &smtpProtocol{ehloName: config.EffectiveEHLOName(), expectBanner: config.ExpectBanner}
	return runMailCheck(ctx, models.MonitorTypeSMTP, config.MailServerConfig, timeoutSeconds, c.blockPrivateIPs, c.allowedCIDRs, proto)
}

type smtpProtocol struct {
	ehloName     string
	expectBanner string
}

// smtpReply is one (possibly multi-line) SMTP reply: the code and each
// line's text after it.
type smtpReply struct {
	code  int
	lines []string
}

// summary is the reply as one line, for messages ("535 5.7.8 bad").
func (r smtpReply) summary() string {
	return strings.TrimSpace(strconv.Itoa(r.code) + " " + strings.Join(r.lines, " "))
}

// readReply reads lines until the last of a reply ("ddd " or a bare "ddd";
// continuation lines are "ddd-").
func (p *smtpProtocol) readReply(s *mailSession, step string) (smtpReply, error) {
	var reply smtpReply
	for {
		line, err := s.readLine(step)
		if err != nil {
			return reply, err
		}
		if len(line) < 3 {
			return reply, fmt.Errorf("%s: malformed reply %q", step, s.text(line))
		}
		code, err := strconv.Atoi(line[:3])
		if err != nil || code < 200 || code > 599 {
			return reply, fmt.Errorf("%s: malformed reply %q", step, s.text(line))
		}
		if reply.code != 0 && code != reply.code {
			return reply, fmt.Errorf("%s: malformed multi-line reply", step)
		}
		reply.code = code
		more := len(line) > 3 && line[3] == '-'
		if len(line) > 3 && line[3] != '-' && line[3] != ' ' {
			return reply, fmt.Errorf("%s: malformed reply %q", step, s.text(line))
		}
		if len(line) > 4 {
			reply.lines = append(reply.lines, line[4:])
		}
		if !more {
			return reply, nil
		}
	}
}

func (p *smtpProtocol) command(s *mailSession, step, line string) (smtpReply, error) {
	if err := s.writeLine(step, line); err != nil {
		return smtpReply{}, err
	}
	return p.readReply(s, step)
}

func (p *smtpProtocol) startTLSVerb() string { return "STARTTLS" }

func (p *smtpProtocol) greeting(s *mailSession, _ *mailMetrics) (string, error) {
	reply, err := p.readReply(s, "greeting")
	banner := strings.Join(reply.lines, " ")
	if err != nil {
		return banner, err
	}
	if reply.code != 220 {
		return banner, fmt.Errorf("greeting: server refused the session: %s", s.text(reply.summary()))
	}
	if p.expectBanner != "" && !strings.Contains(banner, p.expectBanner) {
		return banner, fmt.Errorf("greeting: banner does not contain %q: %s", p.expectBanner, s.text(banner))
	}
	return banner, nil
}

// capabilities sends EHLO; a server that refuses it (5xx) gets HELO and so
// advertises nothing (no STARTTLS, no AUTH).
func (p *smtpProtocol) capabilities(s *mailSession) ([]string, error) {
	reply, err := p.command(s, "EHLO", "EHLO "+p.ehloName)
	if err != nil {
		return nil, err
	}
	if reply.code == 250 {
		if len(reply.lines) <= 1 {
			return nil, nil
		}
		return reply.lines[1:], nil
	}
	if reply.code < 500 {
		return nil, fmt.Errorf("EHLO rejected: %s", s.text(reply.summary()))
	}
	helo, err := p.command(s, "HELO", "HELO "+p.ehloName)
	if err != nil {
		return nil, err
	}
	if helo.code != 250 {
		return nil, fmt.Errorf("EHLO and HELO rejected: %s", s.text(helo.summary()))
	}
	return nil, nil
}

func (p *smtpProtocol) offersStartTLS(caps []string) bool {
	return hasCapability(caps, "STARTTLS")
}

func (p *smtpProtocol) startTLS(s *mailSession) error {
	reply, err := p.command(s, "STARTTLS", "STARTTLS")
	if err != nil {
		return err
	}
	if reply.code != 220 {
		return fmt.Errorf("STARTTLS rejected: %s", s.text(reply.summary()))
	}
	return nil
}

// smtpAuthMechanisms lists the SASL mechanisms an EHLO reply advertises
// ("AUTH PLAIN LOGIN", and the pre-standard "AUTH=PLAIN LOGIN").
func smtpAuthMechanisms(caps []string) []string {
	var mechs []string
	for _, c := range caps {
		fields := strings.Fields(c)
		if len(fields) == 0 {
			continue
		}
		first := strings.ToUpper(fields[0])
		switch {
		case first == "AUTH":
			mechs = append(mechs, fields[1:]...)
		case strings.HasPrefix(first, "AUTH="):
			mechs = append(mechs, fields[0][len("AUTH="):])
			mechs = append(mechs, fields[1:]...)
		}
	}
	return mechs
}

func (p *smtpProtocol) login(s *mailSession, caps []string, username, password string) (bool, error) {
	mechs := smtpAuthMechanisms(caps)
	has := func(name string) bool {
		for _, m := range mechs {
			if strings.EqualFold(m, name) {
				return true
			}
		}
		return false
	}
	enc := base64.StdEncoding
	switch {
	case len(mechs) == 0:
		return false, fmt.Errorf("AUTH not advertised")
	case has("PLAIN"):
		reply, err := p.command(s, "AUTH PLAIN", "AUTH PLAIN "+enc.EncodeToString([]byte("\x00"+username+"\x00"+password)))
		if err != nil {
			return true, err
		}
		return true, p.authOutcome(s, reply)
	case has("LOGIN"):
		reply, err := p.command(s, "AUTH LOGIN", "AUTH LOGIN")
		if err != nil {
			return true, err
		}
		for _, value := range []string{username, password} {
			if reply.code != 334 {
				return true, p.authOutcome(s, reply)
			}
			if reply, err = p.command(s, "AUTH LOGIN", enc.EncodeToString([]byte(value))); err != nil {
				return true, err
			}
		}
		return true, p.authOutcome(s, reply)
	default:
		return false, fmt.Errorf("AUTH PLAIN or LOGIN not advertised (server offers %s)", s.text(strings.Join(mechs, " ")))
	}
}

// authOutcome turns the final AUTH reply into the login result. A 334 here
// is a challenge nobody asked for: the exchange is cancelled with "*".
func (p *smtpProtocol) authOutcome(s *mailSession, reply smtpReply) error {
	switch {
	case reply.code == 235:
		return nil
	case reply.code == 334:
		_, _ = p.command(s, "AUTH", "*")
		return fmt.Errorf("authentication rejected: unexpected challenge")
	case reply.code >= 500:
		return fmt.Errorf("authentication rejected: %s", s.text(reply.summary()))
	default:
		return fmt.Errorf("authentication failed: %s", s.text(reply.summary()))
	}
}

func (p *smtpProtocol) goodbye(s *mailSession) {
	_, _ = p.command(s, "QUIT", "QUIT")
}
