package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"

	"github.com/yassinebenameur/probara/shared/models"
)

// IMAPChecker implements Checker for imap monitors: the "* OK" (or PREAUTH)
// greeting, CAPABILITY, STARTTLS when asked, LOGIN when credentials are set,
// LOGOUT. It never selects or examines a mailbox. The session engine is
// runMailCheck (mail_common.go).
type IMAPChecker struct {
	blockPrivateIPs bool
	allowedCIDRs    []*net.IPNet
}

// NewIMAPChecker creates a new IMAP checker.
func NewIMAPChecker(blockPrivateIPs bool, allowedCIDRs []*net.IPNet) *IMAPChecker {
	return &IMAPChecker{blockPrivateIPs: blockPrivateIPs, allowedCIDRs: allowedCIDRs}
}

// Check performs one IMAP check.
func (c *IMAPChecker) Check(ctx context.Context, configRaw json.RawMessage, timeoutSeconds int) CheckResult {
	var config models.IMAPMonitorConfig
	if err := json.Unmarshal(configRaw, &config); err != nil {
		errMsg := fmt.Sprintf("failed to unmarshal imap config: %v", err)
		return CheckResult{Status: "error", ErrorMessage: &errMsg}
	}
	if err := config.Validate(); err != nil {
		errMsg := err.Error()
		return CheckResult{Status: "error", ErrorMessage: &errMsg}
	}
	return runMailCheck(ctx, models.MonitorTypeIMAP, config.MailServerConfig, timeoutSeconds, c.blockPrivateIPs, c.allowedCIDRs, &imapProtocol{})
}

type imapProtocol struct {
	tag     int
	preauth bool
}

func (p *imapProtocol) nextTag() string {
	p.tag++
	return "a" + strconv.Itoa(p.tag)
}

// imapLiteral matches a line ending in a literal announcement, {n} or {n+}:
// n bytes of data follow the line and belong to the same response.
var imapLiteral = regexp.MustCompile(`\{(\d{1,9})\+?\}$`)

// imapTagged is the tagged completion of a command.
type imapTagged struct {
	status string // OK, NO or BAD
	text   string // the rest of the line
}

// readUntilTagged reads untagged lines (literals skipped) until the line
// tagged tag, and returns the untagged lines and the completion.
func (p *imapProtocol) readUntilTagged(s *mailSession, step, tag string) ([]string, imapTagged, error) {
	var untagged []string
	for {
		line, err := s.readLine(step)
		if err != nil {
			return untagged, imapTagged{}, err
		}
		if m := imapLiteral.FindStringSubmatch(line); m != nil {
			n, _ := strconv.Atoi(m[1])
			if err := s.discard(step, n); err != nil {
				return untagged, imapTagged{}, err
			}
		}
		if rest, ok := strings.CutPrefix(line, tag+" "); ok {
			status, text, _ := strings.Cut(rest, " ")
			return untagged, imapTagged{status: strings.ToUpper(status), text: text}, nil
		}
		untagged = append(untagged, line)
	}
}

func (p *imapProtocol) command(s *mailSession, step, cmd string) ([]string, imapTagged, error) {
	tag := p.nextTag()
	if err := s.writeLine(step, tag+" "+cmd); err != nil {
		return nil, imapTagged{}, err
	}
	return p.readUntilTagged(s, step, tag)
}

func (p *imapProtocol) startTLSVerb() string { return "STARTTLS" }

func (p *imapProtocol) greeting(s *mailSession, m *mailMetrics) (string, error) {
	line, err := s.readLine("greeting")
	if err != nil {
		return "", err
	}
	upper := strings.ToUpper(line)
	switch {
	case strings.HasPrefix(upper, "* OK"):
		return strings.TrimSpace(line[len("* OK"):]), nil
	case strings.HasPrefix(upper, "* PREAUTH"):
		p.preauth = true
		m.Preauth = true
		return strings.TrimSpace(line[len("* PREAUTH"):]), nil
	case strings.HasPrefix(upper, "* BYE"):
		return strings.TrimSpace(line[len("* BYE"):]), fmt.Errorf("greeting: server refused the session: %s", s.text(line))
	default:
		return line, fmt.Errorf("greeting: unexpected greeting: %s", s.text(line))
	}
}

func (p *imapProtocol) capabilities(s *mailSession) ([]string, error) {
	untagged, done, err := p.command(s, "CAPABILITY", "CAPABILITY")
	if err != nil {
		return nil, err
	}
	var caps []string
	for _, line := range untagged {
		if rest, ok := cutPrefixFold(line, "* CAPABILITY "); ok {
			caps = append(caps, strings.Fields(rest)...)
		}
	}
	if done.status != "OK" {
		return caps, fmt.Errorf("CAPABILITY failed: %s %s", done.status, s.text(done.text))
	}
	return caps, nil
}

func (p *imapProtocol) offersStartTLS(caps []string) bool {
	return hasCapability(caps, "STARTTLS")
}

func (p *imapProtocol) startTLS(s *mailSession) error {
	// STARTTLS is only valid before authentication (RFC 9051 §6.2.1).
	if p.preauth {
		return fmt.Errorf("STARTTLS not possible: the server greeted with PREAUTH")
	}
	_, done, err := p.command(s, "STARTTLS", "STARTTLS")
	if err != nil {
		return err
	}
	if done.status != "OK" {
		return fmt.Errorf("STARTTLS rejected: %s %s", done.status, s.text(done.text))
	}
	return nil
}

func (p *imapProtocol) login(s *mailSession, caps []string, username, password string) (bool, error) {
	if p.preauth {
		// Already authenticated by the connection itself: no login to test.
		return false, nil
	}
	// RFC 9051 §6.2.3: a client MUST NOT send LOGIN when the server
	// advertises LOGINDISABLED, which servers do on a cleartext channel.
	if hasCapability(caps, "LOGINDISABLED") {
		return false, fmt.Errorf("LOGIN disabled: the server advertises LOGINDISABLED on this connection (use starttls or tls)")
	}
	tag := p.nextTag()
	line := tag + " LOGIN "
	for i, arg := range []string{username, password} {
		if i > 0 {
			line += " "
		}
		if imapQuotable(arg) {
			line += imapQuote(arg)
			continue
		}
		// A synchronizing literal: announce, wait for "+", send the bytes.
		if err := s.writeLine("LOGIN", line+"{"+strconv.Itoa(len(arg))+"}"); err != nil {
			return true, err
		}
		cont, err := s.readLine("LOGIN")
		if err != nil {
			return true, err
		}
		if !strings.HasPrefix(cont, "+") {
			return true, fmt.Errorf("authentication rejected: %s", s.text(strings.TrimPrefix(cont, tag+" ")))
		}
		if err := s.write("LOGIN", arg); err != nil {
			return true, err
		}
		line = ""
	}
	if err := s.writeLine("LOGIN", line); err != nil {
		return true, err
	}
	_, done, err := p.readUntilTagged(s, "LOGIN", tag)
	if err != nil {
		return true, err
	}
	switch done.status {
	case "OK":
		return true, nil
	case "NO":
		return true, fmt.Errorf("authentication rejected: NO %s", s.text(done.text))
	default:
		return true, fmt.Errorf("LOGIN rejected: %s %s", done.status, s.text(done.text))
	}
}

func (p *imapProtocol) goodbye(s *mailSession) {
	_, _, _ = p.command(s, "LOGOUT", "LOGOUT")
}

// imapQuotable reports whether v can travel as an IMAP quoted string:
// 7-bit text without CR, LF or NUL (validation refuses those anyway).
func imapQuotable(v string) bool {
	for i := 0; i < len(v); i++ {
		if v[i] >= 0x80 || v[i] == '\r' || v[i] == '\n' || v[i] == 0 {
			return false
		}
	}
	return true
}

// imapQuote renders v as a quoted string, escaping \ and ".
func imapQuote(v string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v) + `"`
}

func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return s, false
}
