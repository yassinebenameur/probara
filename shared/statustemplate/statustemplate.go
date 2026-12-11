// Package statustemplate holds the default public status page template and
// the helpers shared by the status-page renderer and the admin API. The API
// exports DefaultSource so customers can download it as a starting point, and
// validates uploaded template sources with Validate; the renderer parses both
// the default and customer templates through New so every template runs with
// the same function map (and therefore the same contract).
package statustemplate

import (
	_ "embed"
	"fmt"
	"html/template"
	"strings"

	"github.com/yassinebenameur/probara/shared/models"
)

// DefaultSource is the default built-in public status page template. It is
// the template served when a status page has no published custom template
// and its template setting is "default" (builtin.go lists every built-in),
// and the source handed to customers as the starting point for
// customization.
//
//go:embed default.gohtml
var DefaultSource string

// ServiceWorkerSource is the push service worker the status-page service
// serves at /public/status/sw.js. It lives here beside the template because
// the two are one unit: the template registers this worker, and the payload
// fields the worker reads are produced by the push sender.
//
// It is the only status page asset that cannot be inlined -- a service worker
// must be fetched from a real URL for its scope to mean anything.
//
//go:embed sw.js
var ServiceWorkerSource string

// MaxSourceSize bounds customer-supplied template sources. The default
// template is ~130KB; 512KB leaves generous room without letting a template
// balloon render cost or DB rows.
const MaxSourceSize = 512 * 1024

// Uptime strip cell counts. These are both defaults baked into the render
// view and the values returned by the template functions below, so custom
// templates draw strips with the same resolution as the built-in one.
//
// The 1h range has 60 one-minute buckets, so its cell counts divide 60
// exactly: one cell per minute on the page-level and expanded strips, one cell
// per two minutes on a monitor row.
const (
	GlobalUptimeStripCells       = 48
	GlobalUptime7dStripCells     = 70
	MonitorUptimeStripCells      = 36
	LongRangeMonitorStripCells   = 60
	LongRangeExpandedStripCells  = 90
	ShortRangeGlobalStripCells   = 60
	ShortRangeMonitorStripCells  = 30
	ShortRangeExpandedStripCells = 60
)

// typeIcons maps each monitor type to a feather icon name. It must cover
// models.AllMonitorTypes (TestTypeIconCoversEveryMonitorType).
var typeIcons = map[models.MonitorType]string{
	models.MonitorTypeHTTP:             "globe",
	models.MonitorTypePing:             "wifi",
	models.MonitorTypeDNS:              "search",
	models.MonitorTypeGRPC:             "cpu",
	models.MonitorTypeGroup:            "layers",
	models.MonitorTypeAgent:            "monitor",
	models.MonitorTypePush:             "upload-cloud",
	models.MonitorTypeSIP:              "phone",
	models.MonitorTypeSyntheticAPI:     "code",
	models.MonitorTypeSyntheticBrowser: "monitor-check",
	models.MonitorTypeRedis:            "database",
	models.MonitorTypePostgres:         "database",
	models.MonitorTypeMySQL:            "database",
	models.MonitorTypeMongoDB:          "database",
	models.MonitorTypeRabbitMQ:         "database",
	models.MonitorTypeTCP:              "link",
	models.MonitorTypeWebSocket:        "repeat",
	models.MonitorTypePrometheus:       "bar-chart-2",
	models.MonitorTypeDomain:           "calendar",
	models.MonitorTypeUDP:              "send",
	models.MonitorTypeNTP:              "clock",
	models.MonitorTypeSMTP:             "mail",
	models.MonitorTypeIMAP:             "mail",
	models.MonitorTypePOP3:             "mail",
	models.MonitorTypeSSH:              "terminal",
	models.MonitorTypeMSSQL:            "database",
}

// TypeIcon maps a monitor type to the feather-style icon name templates get
// from the typeIcon function. Unknown types get the generic "activity".
func TypeIcon(kind string) string {
	if icon, ok := typeIcons[models.MonitorType(kind)]; ok {
		return icon
	}
	return "activity"
}

// GlobalStripCells returns the number of cells in the page-level uptime strip
// for a range name ("1h", "24h", "7d", "30d", "90d"). Unknown names get the
// 24h count.
func GlobalStripCells(rangeName string) int {
	switch rangeName {
	case "1h":
		return ShortRangeGlobalStripCells
	case "7d":
		return GlobalUptime7dStripCells
	case "30d", "90d":
		return LongRangeExpandedStripCells
	default:
		return GlobalUptimeStripCells
	}
}

// MonitorStripCells returns the number of cells in a monitor row's uptime
// strip for a range name.
func MonitorStripCells(rangeName string) int {
	switch rangeName {
	case "1h":
		return ShortRangeMonitorStripCells
	case "30d", "90d":
		return LongRangeMonitorStripCells
	default:
		return MonitorUptimeStripCells
	}
}

// ExpandedStripCells returns the number of cells in a monitor's expanded
// detail uptime strip for a range name.
func ExpandedStripCells(rangeName string) int {
	switch rangeName {
	case "1h":
		return ShortRangeExpandedStripCells
	case "30d", "90d":
		return LongRangeExpandedStripCells
	default:
		return MonitorUptimeStripCells
	}
}

// NoncePlaceholder is what {{cspNonce}} renders. The status-page service
// swaps it for a fresh per-response nonce after the (cached) render, so one
// rendered page serves many responses, each with its own nonce matching its
// own Content-Security-Policy header. It is plain ASCII letters and
// underscores, so html/template emits it unchanged in every context.
const NoncePlaceholder = "__probara_csp_nonce_c7f19e2a__"

// NonceToken is the literal a page's custom head/footer HTML may contain to
// receive the nonce (that HTML is data, not template source, so the template
// function cannot run inside it); the renderer substitutes it too.
const NonceToken = "{{cspNonce}}"

// CSPNonce is the cspNonce template function: inline <script> elements carry
// nonce="{{cspNonce}}" to run under the strict status-page CSP.
func CSPNonce() string { return NoncePlaceholder }

// FuncMap is the complete set of functions available to status page
// templates, custom or default. Adding a function here extends the customer
// template contract; removing or renaming one breaks published templates, so
// treat this map as append-only.
func FuncMap() template.FuncMap {
	return template.FuncMap{
		"expandedStripCells": ExpandedStripCells,
		"globalStripCells":   GlobalStripCells,
		"join":               strings.Join,
		"monitorStripCells":  MonitorStripCells,
		"typeIcon":           TypeIcon,
		"cspNonce":           CSPNonce,
	}
}

// New parses source as a public status page template with the standard
// function map. html/template's contextual autoescaping applies, so template
// authors cannot accidentally break out of HTML/JS/CSS contexts with data
// values; only literal template text is emitted verbatim.
func New(name, source string) (*template.Template, error) {
	return template.New(name).Funcs(FuncMap()).Parse(source)
}

// Validate checks a customer-supplied template source without executing it:
// non-empty, within MaxSourceSize, and parseable with the standard function
// map. Parse errors are returned verbatim (they include the line number) so
// the editor can surface them to the author.
func Validate(source string) error {
	if strings.TrimSpace(source) == "" {
		return fmt.Errorf("template source is empty")
	}
	if len(source) > MaxSourceSize {
		return fmt.Errorf("template source is %d bytes; the maximum is %d", len(source), MaxSourceSize)
	}
	if _, err := New("candidate", source); err != nil {
		return err
	}
	return nil
}
