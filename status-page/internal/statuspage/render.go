package statuspage

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yassinebenameur/probara/shared/models"
	"github.com/yassinebenameur/probara/shared/statustemplate"
)

type statusPageRenderView struct {
	ID               string
	Slug             string
	Title            string
	Description      string
	HasDescription   bool
	LogoURL          *string
	HasLogo          bool
	PrimaryColor     string
	SecondaryColor   string
	DefaultTheme     string
	AllowThemeToggle bool
	// PushEnabled is the page opt-in AND a configured VAPID keypair. The
	// template renders the notification control only when it is true, and the
	// subscribe handler re-checks the same conjunction server-side -- the
	// control's presence is never the authority.
	PushEnabled bool
	// PushPublicKey is the VAPID application server key, base64url. Not a
	// secret: it ships inside every rendered page by design.
	PushPublicKey       string
	ShowFooter          bool
	FooterText          string
	ShowGlobalUptime    bool
	ShowMonitorUptime   bool
	ShowToolbar         bool
	ShowSearchControls  bool
	ShowRangeSelector   bool
	ShowLayoutControl   bool
	DefaultRange        string
	GlobalStripCells    int
	MonitorStripCells   int
	OverallStatus       string
	OverallTone         string
	OverallStatusLabel  string
	OverallSummary      string
	OperationalCount    int
	DegradedCount       int
	DownCount           int
	UnknownCount        int
	IssueCount          int
	MonitorCount        int
	MaintenanceCount    int
	GlobalUptimePercent string
	// The 1h fields were added after the others; custom templates that do
	// not reference them keep working (template data is append-only).
	GlobalUptime1hJSON  string
	GlobalUptime1hValue string
	GlobalUptime24JSON  string
	GlobalUptime7JSON   string
	GlobalUptime30JSON  string
	GlobalUptime90JSON  string
	GlobalUptime24Value string
	GlobalUptime7Value  string
	GlobalUptime30Value string
	GlobalUptime90Value string
	// Tenant-authored branding injections. Typed CSS/HTML on purpose: the
	// tenant admin writes them for their own public page, so they bypass
	// autoescaping and are emitted verbatim into the default template.
	CustomCSS          template.CSS
	CustomHeadHTML     template.HTML
	CustomFooterHTML   template.HTML
	Sections           []statusPageSectionView
	Monitors           []statusPageMonitorView
	Incidents          []statusPageIncidentView
	MaintenanceWindows []statusPageMaintenanceView
	// Head metadata (seo.go), added later: SEOTitle is the <title> and
	// og:title, MetaDescription the description tags, SiteName og:site_name,
	// CanonicalURL the canonical link and og:url ("" when the public origin
	// is unknown), OGImageURL the logo when it is an absolute URL, Robots
	// the robots meta content, FeedURL and SummaryURL the Atom feed and
	// summary.json.
	SEOTitle        string
	MetaDescription string
	SiteName        string
	CanonicalURL    string
	OGImageURL      string
	Robots          string
	FeedURL         string
	SummaryURL      string
	// SubscribeEnabled shows the email subscribe form (subscribe.go);
	// SubscribeAction is its target, a plain form POST that works without
	// script. Custom templates may render the same form with these fields.
	SubscribeEnabled bool
	SubscribeAction  string
	// Added with the classic built-in (render_classic.go); every template
	// receives them. BannerTitle is one concise overall state ("All systems
	// operational", "Degraded performance", "Partial outage", "Major
	// outage", "Maintenance in progress", "Some services are not
	// reporting"), BannerTone its tone (ok, warn, down, maint, unknown) and
	// BannerSummary one line on what is affected ("" when all is well).
	// RenderedAtISO is when this HTML was rendered (RFC 3339 UTC), so a
	// script can say how old a cached render is.
	BannerTitle   string
	BannerTone    string
	BannerSummary string
	RenderedAtISO string
	// ActiveIncidents are the unresolved incidents, PastIncidents the
	// resolved ones, newest first; IncidentHistory is the last seven UTC
	// days, newest first, each with the resolved incidents that started that
	// day (or were resolved that day after starting earlier) and an empty
	// list for a quiet day.
	ActiveIncidents []statusPageIncidentView
	PastIncidents   []statusPageIncidentView
	IncidentHistory []statusPageIncidentDayView
	// AccentColor is the page's primary colour when one is set, else
	// Probara's orange; AccentInk is the text colour readable on it.
	AccentColor string
	AccentInk   string
}

const (
	defaultStatusPageRange  = "24h"
	globalUptimeStripCells  = statustemplate.GlobalUptimeStripCells
	monitorUptimeStripCells = statustemplate.MonitorUptimeStripCells
)

type statusPageIncidentView struct {
	Title                  string
	State                  string
	StateLabel             string
	ToneClass              string
	Summary                string
	AffectedComponentsText string
	LatestUpdate           string
	ResolvedAtLabel        string
	// Added with the classic built-in: IsActive is "not resolved",
	// AffectsText "Affects A, B" (or "Affects all services"),
	// PublishedAtISO the publication time (RFC 3339 UTC), and Updates every
	// public update, newest first, ending with the summary as the original
	// post when it has one.
	IsActive       bool
	AffectsText    string
	PublishedAtISO string
	Updates        []statusPageIncidentUpdateView
}

// statusPageIncidentUpdateView is one public update of an incident.
// StateLabel is the incident's current state on the newest entry and
// "Update" on the older ones (an update does not record the state it was
// posted in). TimeText is "15:04 UTC", prefixed with "Jan 2, " when the
// update falls on another UTC day than DayISO, the day the template shows
// it under; AtISO is the instant in RFC 3339 UTC for local-time scripts.
type statusPageIncidentUpdateView struct {
	AtISO      string
	DayISO     string
	TimeText   string
	StateLabel string
	Message    string
}

// statusPageIncidentDayView is one UTC day of incident history.
type statusPageIncidentDayView struct {
	DateISO   string
	DateText  string
	Incidents []statusPageIncidentView
}

type statusPageMaintenanceView struct {
	Title                  string
	Description            string
	StateLabel             string
	IsActive               bool
	TimeRangeText          string
	AffectedComponentsText string
	// RepeatText is set for a repeating window: "Repeats" plus the next
	// starts that fall within the look-ahead.
	RepeatText string
	// StartsAtISO/EndsAtISO and NextStartsISO (space-separated) are the
	// same instants in RFC 3339 UTC. The default template carries them as
	// data attributes so its script can show the visitor's local time with
	// the server-rendered UTC text alongside; without scripts the UTC text
	// stays as it is.
	StartsAtISO   string
	EndsAtISO     string
	NextStartsISO string
	// AffectsText is "Affects A, B" (classic built-in wording).
	AffectsText string
}

type statusPageSectionView struct {
	ID               string
	Title            string
	MonitorCount     int
	OperationalCount int
	DegradedCount    int
	DownCount        int
	MaintenanceCount int
	UnknownCount     int
	ToneClass        string
	StatusSummary    string
	Monitors         []statusPageMonitorView
}

type statusPageMonitorView struct {
	ID                     string
	Name                   string
	URL                    string
	Type                   string
	TypeLabel              string
	TypeBadge              string
	Status                 string
	ToneClass              string
	StatusLabel            string
	StatusRank             int
	SearchText             string
	SummaryMetric          string
	SummaryCaption         string
	LastCheckAgo           string
	LastCheckUnix          int64
	LatencyText            string
	LatencySort            int
	UptimeText             string
	Uptime1hValue          string
	Uptime24Value          string
	Uptime7Value           string
	Uptime30Value          string
	Uptime90Value          string
	UptimeSort             float64
	TagsText               string
	Tags                   []string
	MonitorDetailLine      string
	TLSDetail              string
	CertExpiresSoon        bool
	History1hJSON          string
	ExpandedHistory1hJSON  string
	History24hJSON         string
	History7dJSON          string
	History30dJSON         string
	History90dJSON         string
	ExpandedHistory30dJSON string
	ExpandedHistory90dJSON string
	History1yJSON          string
	// Added with the classic built-in: StatusWord is the visitor wording
	// (Operational, Degraded, Outage, Maintenance, Unknown). Bars is the
	// 24-hour strip ready to draw: one entry per cell with its tone (ok,
	// warn, down, none) and tooltip, each hourly slot repeated so the strip
	// has about 90 cells. Bars<range>JSON are the 24h/7d/30d/90d strips at
	// their native resolution, [{label, uptime}] with one point per hour or
	// day (uptime -1 = no data). All are empty when the page hides monitor
	// uptime.
	StatusWord  string
	Bars        []statusPageBarView
	Bars24hJSON string
	Bars7dJSON  string
	Bars30dJSON string
	Bars90dJSON string
}

// The template function contract (typeIcon, strip cell counts, join) lives in
// shared/statustemplate so the admin API validates customer templates against
// the exact function map they render with.
var (
	globalStripCellCount   = statustemplate.GlobalStripCells
	monitorStripCellCount  = statustemplate.MonitorStripCells
	expandedStripCellCount = statustemplate.ExpandedStripCells
)

// builtinTemplates holds every built-in template (statustemplate.Builtins),
// parsed once at package init; the sources are large, so re-parsing per
// request is wasteful. Execute is safe for concurrent use.
var builtinTemplates = func() map[string]*template.Template {
	parsed := make(map[string]*template.Template)
	for _, b := range statustemplate.Builtins() {
		parsed[b.Name] = template.Must(statustemplate.New("public_status_page_"+b.Name, b.Source))
	}
	return parsed
}()

// builtinTemplateFor returns the built-in a page's template setting names;
// an unknown or empty name renders the default.
func builtinTemplateFor(name string) *template.Template {
	return builtinTemplates[statustemplate.NormalizeBuiltin(name)]
}

// customTemplateCache caches parsed customer templates keyed by
// pageID:version so steady-state renders skip re-parsing ~100KB of source per
// request. A publish creates a new version (new key); the map is reset
// wholesale when over cap (same eviction strategy as the slug cache).
const customTemplateCacheCap = 128

var customTemplateCache = struct {
	mu      sync.Mutex
	entries map[string]*template.Template
}{entries: make(map[string]*template.Template)}

func customTemplateFor(pageID string, version int, source string) (*template.Template, error) {
	key := fmt.Sprintf("%s:%d", pageID, version)
	customTemplateCache.mu.Lock()
	if tmpl, ok := customTemplateCache.entries[key]; ok {
		customTemplateCache.mu.Unlock()
		return tmpl, nil
	}
	customTemplateCache.mu.Unlock()

	tmpl, err := statustemplate.New("custom_status_page", source)
	if err != nil {
		return nil, err
	}

	customTemplateCache.mu.Lock()
	if len(customTemplateCache.entries) >= customTemplateCacheCap {
		customTemplateCache.entries = make(map[string]*template.Template)
	}
	customTemplateCache.entries[key] = tmpl
	customTemplateCache.mu.Unlock()
	return tmpl, nil
}

func renderPublicStatusPage(data *StatusPageData) (string, error) {
	html, _, err := renderStatusPageHTML(data)
	return html, err
}

// renderStatusPageHTML renders data with the page's published custom template
// when one exists, falling back to the built-in template its template setting
// selects if the custom one fails to parse or execute. customErr reports that
// failure so callers can log it; a page must keep serving on a broken
// template, never 500.
func renderStatusPageHTML(data *StatusPageData) (html string, customErr error, err error) {
	return renderStatusPageView(data, buildStatusPageRenderView(data))
}

// renderStatusPageView is renderStatusPageHTML for an already built view, so
// a build that also derives summary.json from the view builds it once.
func renderStatusPageView(data *StatusPageData, view statusPageRenderView) (html string, customErr error, err error) {
	if strings.TrimSpace(data.CustomTemplateSource) != "" {
		tmpl, cerr := customTemplateFor(data.ID, data.CustomTemplateVersion, data.CustomTemplateSource)
		if cerr == nil {
			var buf bytes.Buffer
			if cerr = tmpl.Execute(&buf, view); cerr == nil {
				return buf.String(), nil, nil
			}
		}
		customErr = cerr
	}

	var buf bytes.Buffer
	if err := builtinTemplateFor(data.Template).Execute(&buf, view); err != nil {
		return "", customErr, err
	}
	return buf.String(), customErr, nil
}

// renderStatusPageWithSource renders data with an explicit template source
// (draft previews). No fallback: a broken draft must surface its error to the
// author instead of silently rendering the default page.
func renderStatusPageWithSource(data *StatusPageData, source string) (string, error) {
	tmpl, err := statustemplate.New("draft_status_page", source)
	if err != nil {
		return "", err
	}
	view := buildStatusPageRenderView(data)
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, view); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func buildStatusPageRenderView(data *StatusPageData) statusPageRenderView {
	primary := "#06b6d4"
	if data.PrimaryColor != nil && strings.TrimSpace(*data.PrimaryColor) != "" {
		primary = strings.TrimSpace(*data.PrimaryColor)
	}
	secondary := "#22c55e"
	if data.SecondaryColor != nil && strings.TrimSpace(*data.SecondaryColor) != "" {
		secondary = strings.TrimSpace(*data.SecondaryColor)
	}

	view := statusPageRenderView{
		ID:               data.ID,
		Slug:             data.Slug,
		Title:            data.Title,
		Description:      strings.TrimSpace(derefString(data.Description)),
		HasDescription:   strings.TrimSpace(derefString(data.Description)) != "",
		LogoURL:          data.LogoURL,
		HasLogo:          data.HasLogo,
		PrimaryColor:     primary,
		SecondaryColor:   secondary,
		DefaultTheme:     normalizeTheme(data.DefaultTheme),
		AllowThemeToggle: data.AllowThemeToggle,
		// Both halves required: the page opted in AND the deployment can
		// actually send. Either alone renders a control that cannot work.
		PushEnabled:       data.PushNotificationsEnabled && strings.TrimSpace(data.PushPublicKey) != "",
		PushPublicKey:     strings.TrimSpace(data.PushPublicKey),
		ShowFooter:        data.ShowFooter,
		FooterText:        strings.TrimSpace(derefString(data.CustomFooterText)),
		ShowGlobalUptime:  data.ShowGlobalUptime,
		ShowMonitorUptime: data.ShowMonitorUptime,
		DefaultRange:      defaultStatusPageRange,
		GlobalStripCells:  globalUptimeStripCells,
		MonitorStripCells: monitorUptimeStripCells,
		MonitorCount:      len(data.Monitors),
		CustomCSS:         template.CSS(strings.TrimSpace(data.CustomCSS)),
		CustomHeadHTML:    template.HTML(withNoncePlaceholder(data.CustomHeadHTML)),
		CustomFooterHTML:  template.HTML(withNoncePlaceholder(data.CustomFooterHTML)),
	}

	if view.FooterText == "" {
		view.FooterText = fmt.Sprintf("© %d %s", time.Now().UTC().Year(), data.Title)
	}
	if data.SubscribeFormEnabled {
		// Host-independent like the feed link (the render is cached per
		// slug and served on every host): the page's canonical origin, its
		// custom domain when it has one, else the platform path.
		view.SubscribeEnabled = true
		base := strings.TrimRight(strings.TrimSpace(data.CanonicalURL), "/")
		if base == "" {
			base = "/public/status/" + data.Slug
		}
		view.SubscribeAction = base + subscribeSuffix
	}

	sections := data.Sections
	if len(sections) == 0 && len(data.Monitors) > 0 {
		sections = []StatusPageSectionData{{
			Title:    "Services",
			Position: 0,
			Monitors: data.Monitors,
		}}
	}

	for _, section := range sections {
		renderSection := statusPageSectionView{
			ID:    section.ID,
			Title: strings.TrimSpace(section.Title),
		}
		if renderSection.Title == "" {
			renderSection.Title = "Services"
		}

		for _, monitor := range section.Monitors {
			renderMonitor := buildStatusPageMonitorView(monitor, monitorViewOptionsFor(data))
			renderSection.Monitors = append(renderSection.Monitors, renderMonitor)
			view.Monitors = append(view.Monitors, renderMonitor)
			renderSection.MonitorCount++
			switch renderMonitor.ToneClass {
			case "ok":
				view.OperationalCount++
				renderSection.OperationalCount++
			case "warn":
				view.DegradedCount++
				view.IssueCount++
				renderSection.DegradedCount++
			case "down":
				view.DownCount++
				view.IssueCount++
				renderSection.DownCount++
			case "maint":
				// Planned maintenance is not an issue: it must not flip the
				// header to "Issues detected".
				view.MaintenanceCount++
				renderSection.MaintenanceCount++
			default:
				view.UnknownCount++
				view.IssueCount++
				renderSection.UnknownCount++
			}
		}

		renderSection.ToneClass, renderSection.StatusSummary = sectionStatus(renderSection)
		view.Sections = append(view.Sections, renderSection)
	}

	now := time.Now().UTC()
	for _, incident := range data.Incidents {
		view.Incidents = append(view.Incidents, classicIncidentView(incident, now.Format("2006-01-02")))
	}

	for _, window := range data.MaintenanceWindows {
		view.MaintenanceWindows = append(view.MaintenanceWindows, buildStatusPageMaintenanceView(window))
	}

	view.MonitorCount = len(view.Monitors)

	switch {
	case view.IssueCount > 0:
		view.OverallStatus = "issues"
		view.OverallTone = "warn"
		view.OverallStatusLabel = "Issues detected"
		view.OverallSummary = fmt.Sprintf("%d of %d services need attention", view.IssueCount, view.MonitorCount)
	case view.MaintenanceCount > 0:
		view.OverallStatus = "maintenance"
		view.OverallTone = "maint"
		view.OverallStatusLabel = "Maintenance in progress"
		view.OverallSummary = fmt.Sprintf("%d of %d services under planned maintenance", view.MaintenanceCount, view.MonitorCount)
	default:
		view.OverallStatus = "operational"
		view.OverallTone = "ok"
		view.OverallStatusLabel = "All systems operational"
		view.OverallSummary = fmt.Sprintf("%d monitored services are healthy", view.OperationalCount)
	}

	global1hRaw := sliceToBarPoints(data.UptimeHistory1h)
	global24Raw := sliceToBarPoints(data.UptimeHistory1)
	global7Raw := sliceToBarPoints(trimDailyHistory(data.UptimeHistory7, data.UptimeHistory30, 7))
	global30Raw := sliceToBarPoints(trimDailyHistory(data.UptimeHistory30, data.UptimeHistory90, 30))
	global90Raw := sliceToBarPoints(trimDailyHistory(data.UptimeHistory90, data.UptimeHistory365, 90))
	global1h := fixedStripPoints(global1hRaw, globalStripCellCount("1h"))
	global24 := fixedStripPoints(global24Raw, globalStripCellCount("24h"))
	global7 := fixedStripPoints(global7Raw, globalStripCellCount("7d"))
	global30 := fixedStripPoints(global30Raw, globalStripCellCount("30d"))
	global90 := fixedStripPoints(global90Raw, globalStripCellCount("90d"))
	view.GlobalUptime1hJSON = mustJSON(global1h)
	view.GlobalUptime24JSON = mustJSON(global24)
	view.GlobalUptime7JSON = mustJSON(global7)
	view.GlobalUptime30JSON = mustJSON(global30)
	view.GlobalUptime90JSON = mustJSON(global90)
	view.GlobalUptime1hValue = uptimeValue(averageBarPoints(global1hRaw))
	view.GlobalUptime24Value = uptimeValue(averageBarPoints(global24Raw))
	view.GlobalUptime7Value = uptimeValue(averageBarPoints(global7Raw))
	view.GlobalUptime30Value = uptimeValue(averageBarPoints(global30Raw))
	view.GlobalUptime90Value = uptimeValue(averageBarPoints(global90Raw))
	view.GlobalUptimePercent = view.GlobalUptime24Value
	view.ShowSearchControls = view.MonitorCount > 1
	view.ShowRangeSelector = view.ShowGlobalUptime || view.ShowMonitorUptime
	view.ShowToolbar = view.ShowSearchControls
	view.ShowLayoutControl = true
	sort.Slice(view.Incidents, func(i, j int) bool {
		return incidentStateRank(view.Incidents[i].State) < incidentStateRank(view.Incidents[j].State)
	})

	seo := resolvePageSEO(data)
	view.SEOTitle = seo.Title
	view.MetaDescription = seo.Description
	view.SiteName = seo.SiteName
	view.CanonicalURL = seo.CanonicalURL
	view.OGImageURL = seo.OGImageURL
	view.Robots = seo.Robots
	view.FeedURL = seo.FeedURL
	view.SummaryURL = seo.SummaryURL

	applyClassicView(&view, data, now)

	return view
}

// sectionStatus rolls a section's monitor tones up to a single worst-status
// tone plus a short human summary shown next to the section title.
func sectionStatus(section statusPageSectionView) (string, string) {
	switch {
	case section.DownCount > 0:
		return "down", fmt.Sprintf("%d down", section.DownCount)
	case section.DegradedCount > 0:
		return "warn", fmt.Sprintf("%d degraded", section.DegradedCount)
	case section.UnknownCount > 0:
		return "unknown", fmt.Sprintf("%d unknown", section.UnknownCount)
	case section.MaintenanceCount > 0:
		return "maint", fmt.Sprintf("%d in maintenance", section.MaintenanceCount)
	default:
		return "ok", "Operational"
	}
}

func buildStatusPageIncidentView(incident StatusPageIncident) statusPageIncidentView {
	summary := strings.TrimSpace(incident.Summary)
	if summary == "" {
		summary = "No public summary is available yet."
	}

	state := strings.TrimSpace(incident.State)
	stateLabel := "Investigating"
	toneClass := "down"
	switch state {
	case "identified":
		stateLabel = "Identified"
	case "monitoring":
		stateLabel = "Monitoring"
		toneClass = "warn"
	case "resolved":
		stateLabel = "Resolved"
		toneClass = "ok"
	case "investigating":
		stateLabel = "Investigating"
	default:
		stateLabel = "Incident"
		toneClass = "unknown"
	}

	components := make([]string, 0, len(incident.AffectedComponents))
	for _, component := range incident.AffectedComponents {
		component = strings.TrimSpace(component)
		if component != "" {
			components = append(components, component)
		}
	}
	affectedComponentsText := "Affected services: platform-wide"
	if len(components) > 0 {
		affectedComponentsText = fmt.Sprintf("Affected services: %s", strings.Join(components, ", "))
	}

	latestUpdate := ""
	if len(incident.Updates) > 0 {
		latestUpdate = strings.TrimSpace(incident.Updates[0].Message)
	}

	resolvedAtLabel := ""
	if incident.ResolvedAt != nil {
		resolvedAtLabel = fmt.Sprintf("Resolved %s", relativeTime(*incident.ResolvedAt))
	}

	return statusPageIncidentView{
		Title:                  strings.TrimSpace(incident.Title),
		State:                  state,
		StateLabel:             stateLabel,
		ToneClass:              toneClass,
		Summary:                summary,
		AffectedComponentsText: affectedComponentsText,
		LatestUpdate:           latestUpdate,
		ResolvedAtLabel:        resolvedAtLabel,
		IsActive:               state != "resolved",
		AffectsText:            affectsText(components),
		PublishedAtISO:         publishedAtISO(incident.PublishedAt),
	}
}

func publishedAtISO(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// buildStatusPageMaintenanceView formats a maintenance window for the public
// template. Times are rendered in UTC so the label is unambiguous for viewers
// in any timezone.
func buildStatusPageMaintenanceView(window StatusPageMaintenanceWindow) statusPageMaintenanceView {
	stateLabel := "Scheduled"
	if window.IsActive {
		stateLabel = "In progress"
	}

	start := window.StartsAt.UTC()
	end := window.EndsAt.UTC()
	timeRangeText := fmt.Sprintf("%s – %s UTC", start.Format("Jan 2, 15:04"), end.Format("Jan 2, 15:04"))
	if start.Format("2006-01-02") == end.Format("2006-01-02") {
		timeRangeText = fmt.Sprintf("%s – %s UTC", start.Format("Jan 2, 15:04"), end.Format("15:04"))
	}

	affectedComponentsText := "Affected services: platform-wide"
	if len(window.AffectedMonitors) > 0 {
		affectedComponentsText = fmt.Sprintf("Affected services: %s", strings.Join(window.AffectedMonitors, ", "))
	}

	return statusPageMaintenanceView{
		Title:                  strings.TrimSpace(window.Title),
		Description:            strings.TrimSpace(window.Description),
		StateLabel:             stateLabel,
		IsActive:               window.IsActive,
		TimeRangeText:          timeRangeText,
		AffectedComponentsText: affectedComponentsText,
		RepeatText:             maintenanceRepeatText(window),
		StartsAtISO:            start.Format(time.RFC3339),
		EndsAtISO:              end.Format(time.RFC3339),
		NextStartsISO:          isoList(window.NextStartsAt),
		AffectsText:            affectsText(window.AffectedMonitors),
	}
}

func isoList(times []time.Time) string {
	out := make([]string, len(times))
	for i, t := range times {
		out[i] = t.UTC().Format(time.RFC3339)
	}
	return strings.Join(out, " ")
}

// maintenanceRepeatText labels a repeating window and lists its next starts
// (UTC, like the time range above it).
func maintenanceRepeatText(window StatusPageMaintenanceWindow) string {
	if !window.Repeating {
		return ""
	}
	if len(window.NextStartsAt) == 0 {
		return "Repeats"
	}
	next := make([]string, 0, len(window.NextStartsAt))
	for _, t := range window.NextStartsAt {
		next = append(next, t.UTC().Format("Jan 2, 15:04"))
	}
	return "Repeats · next: " + strings.Join(next, ", ") + " UTC"
}

func incidentStateRank(state string) int {
	switch strings.TrimSpace(state) {
	case "investigating", "identified":
		return 0
	case "monitoring":
		return 1
	case "resolved":
		return 2
	default:
		return 3
	}
}

// monitorViewOptions are the page settings that decide what a monitor row
// may disclose. The view leaves out what they hide, so nothing hidden can
// reach the HTML through an attribute (data-search) or an unguarded field;
// /data applies the same settings (publicPageData).
type monitorViewOptions struct {
	showURL    bool
	showUptime bool
}

func monitorViewOptionsFor(data *StatusPageData) monitorViewOptions {
	return monitorViewOptions{showURL: data.ShowMonitorURL, showUptime: data.ShowMonitorUptime}
}

func buildStatusPageMonitorView(monitor MonitorStatus, opts monitorViewOptions) statusPageMonitorView {
	if !opts.showURL {
		monitor.URL = ""
	}
	lastCheckUnix := int64(0)
	lastCheckAgo := "No recent check"
	if monitor.LastCheckTime != nil {
		lastCheckUnix = monitor.LastCheckTime.Unix()
		lastCheckAgo = relativeTime(*monitor.LastCheckTime)
	}

	latencyText := "—"
	latencySort := -1
	if monitor.LastLatency != nil {
		latencySort = *monitor.LastLatency
		latencyText = fmt.Sprintf("%dms", *monitor.LastLatency)
	}

	uptimeText := "No uptime data"
	uptimeSort := -1.0
	if monitor.Uptime24h != nil {
		uptimeSort = *monitor.Uptime24h
		uptimeText = fmt.Sprintf("%.2f%% uptime", *monitor.Uptime24h)
	}

	detailLine := strings.TrimSpace(monitor.URL)
	if monitor.MonitorType != "agent" && monitor.MonitorType != "push" && monitor.LastLatency != nil {
		detailLine = latencyText
	}
	if detailLine == "" && monitor.LastCheckTime != nil {
		detailLine = lastCheckAgo
	}
	if detailLine == "" {
		detailLine = "No detail available"
	}

	tlsDetail := ""
	if monitor.TLSDaysUntilExpiry != nil {
		tlsDetail = fmt.Sprintf("TLS expires in %d days", *monitor.TLSDaysUntilExpiry)
	} else if strings.TrimSpace(monitor.TLSNotAfter) != "" {
		tlsDetail = fmt.Sprintf("TLS expiry %s", strings.TrimSpace(monitor.TLSNotAfter))
	}

	searchParts := []string{monitor.Name, monitor.URL, monitor.MonitorType, strings.Join(monitor.Tags, " ")}
	metrics := []string{latencyText}
	if opts.showUptime {
		metrics = append(metrics, uptimeText)
	}
	for _, metric := range metrics {
		if metric != "" {
			searchParts = append(searchParts, metric)
		}
	}

	history1hRaw := sliceToBarPoints(monitor.UptimeHistory1h)
	history24Raw := sliceToBarPoints(monitor.UptimeHistory24h)
	history7Raw := sliceToBarPoints(trimDailyHistory(monitor.UptimeHistory7d, monitor.UptimeHistory30d, 7))
	history30Raw := sliceToBarPoints(trimDailyHistory(monitor.UptimeHistory30d, monitor.UptimeHistory90d, 30))
	history90Raw := sliceToBarPoints(trimDailyHistory(monitor.UptimeHistory90d, monitor.UptimeHistory365d, 90))
	history1hMonitor := fixedStripPoints(history1hRaw, monitorStripCellCount("1h"))
	history1hExpanded := fixedStripPoints(history1hRaw, expandedStripCellCount("1h"))
	history24 := fixedStripPoints(history24Raw, monitorStripCellCount("24h"))
	history7 := fixedStripPoints(history7Raw, monitorStripCellCount("7d"))
	history30Monitor := fixedStripPoints(history30Raw, monitorStripCellCount("30d"))
	history90Monitor := fixedStripPoints(history90Raw, monitorStripCellCount("90d"))
	history30Expanded := fixedStripPoints(history30Raw, expandedStripCellCount("30d"))
	history90Expanded := fixedStripPoints(history90Raw, expandedStripCellCount("90d"))
	uptime1hValue := uptimeValue(averageBarPoints(history1hRaw))
	uptime24Value := uptimeValue(averageBarPoints(history24Raw))
	uptime7Value := uptimeValue(averageBarPoints(history7Raw))
	uptime30Value := uptimeValue(averageBarPoints(history30Raw))
	uptime90Value := uptimeValue(averageBarPoints(history90Raw))
	if !opts.showUptime {
		// The template prints the summary metric and the range values in a
		// row's metric column and kiosk tile whatever the setting.
		uptime1hValue, uptime24Value, uptime7Value, uptime30Value, uptime90Value = "—", "—", "—", "—", "—"
		uptimeSort = -1
	}

	view := statusPageMonitorView{
		ID:                     monitor.ID,
		Name:                   monitor.Name,
		URL:                    monitor.URL,
		Type:                   monitor.MonitorType,
		TypeLabel:              typeLabel(monitor.MonitorType),
		TypeBadge:              typeBadge(monitor.MonitorType),
		Status:                 monitor.Status,
		ToneClass:              statusTone(monitor.Status),
		StatusLabel:            monitorStatusLabel(monitor.Status),
		StatusRank:             monitorStatusRank(monitor.Status),
		SearchText:             strings.ToLower(strings.Join(searchParts, " ")),
		SummaryMetric:          uptime24Value,
		SummaryCaption:         monitorUptimeLabel(defaultStatusPageRange),
		LastCheckAgo:           lastCheckAgo,
		LastCheckUnix:          lastCheckUnix,
		LatencyText:            latencyText,
		LatencySort:            latencySort,
		UptimeText:             uptime24Value,
		Uptime1hValue:          uptime1hValue,
		Uptime24Value:          uptime24Value,
		Uptime7Value:           uptime7Value,
		Uptime30Value:          uptime30Value,
		Uptime90Value:          uptime90Value,
		UptimeSort:             uptimeSort,
		TagsText:               strings.Join(monitor.Tags, ", "),
		Tags:                   monitor.Tags,
		MonitorDetailLine:      detailLine,
		TLSDetail:              tlsDetail,
		CertExpiresSoon:        monitor.CertExpiresSoon,
		History1hJSON:          mustJSON(history1hMonitor),
		ExpandedHistory1hJSON:  mustJSON(history1hExpanded),
		History24hJSON:         mustJSON(history24),
		History7dJSON:          mustJSON(history7),
		History30dJSON:         mustJSON(history30Monitor),
		History90dJSON:         mustJSON(history90Monitor),
		ExpandedHistory30dJSON: mustJSON(history30Expanded),
		ExpandedHistory90dJSON: mustJSON(history90Expanded),
		History1yJSON:          mustJSON(sliceToBarPoints(monitor.UptimeHistory365d)),
		StatusWord:             monitorStatusWord(monitor.Status),
	}
	if opts.showUptime {
		applyClassicBars(&view, history24Raw, history7Raw, history30Raw, history90Raw)
	}
	return view
}

func relativeTime(t time.Time) string {
	if t.IsZero() {
		return "No recent check"
	}
	diff := time.Since(t.UTC())
	if diff < 0 {
		diff = 0
	}

	switch {
	case diff < time.Minute:
		return "Just now"
	case diff < time.Hour:
		minutes := int(diff / time.Minute)
		if minutes == 1 {
			return "1 minute ago"
		}
		return fmt.Sprintf("%d minutes ago", minutes)
	case diff < 24*time.Hour:
		hours := int(diff / time.Hour)
		if hours == 1 {
			return "1 hour ago"
		}
		return fmt.Sprintf("%d hours ago", hours)
	default:
		days := int(diff / (24 * time.Hour))
		if days == 1 {
			return "1 day ago"
		}
		return fmt.Sprintf("%d days ago", days)
	}
}

func monitorUptimeLabel(rangeName string) string {
	switch rangeName {
	case "1h":
		return "1h uptime"
	case "24h":
		return "24h uptime"
	case "7d":
		return "7d uptime"
	case "90d":
		return "90d uptime"
	default:
		return "30d uptime"
	}
}

func monitorStatusLabel(status string) string {
	switch status {
	case "up":
		return "Healthy"
	case "degraded":
		return "Degraded"
	case "down":
		return "Down"
	case "error":
		return "Error"
	case "maintenance":
		return "Maintenance"
	default:
		return "Unknown"
	}
}

func monitorStatusRank(status string) int {
	switch status {
	case "down":
		return 0
	case "error":
		return 1
	case "degraded":
		return 2
	case "maintenance":
		return 3
	case "unknown":
		return 4
	case "up":
		return 5
	default:
		return 6
	}
}

func statusTone(status string) string {
	switch status {
	case "up":
		return "ok"
	case "degraded":
		return "warn"
	case "down", "error":
		return "down"
	case "maintenance":
		return "maint"
	default:
		return "unknown"
	}
}

// typeLabels and typeBadges are the status page's display names for monitor
// types. Both must cover models.AllMonitorTypes
// (TestTypeLabelAndBadgeCoverEveryMonitorType). A badge sits inline next to
// the monitor name (list badge, kiosk tile), so it is at most five characters
// to keep name columns aligned; database engines collapse to a generic DB and
// the full product name stays available in the detail panel via typeLabel.
var typeLabels = map[models.MonitorType]string{
	models.MonitorTypeHTTP:             "HTTP",
	models.MonitorTypePing:             "Ping",
	models.MonitorTypeDNS:              "DNS",
	models.MonitorTypeGRPC:             "gRPC",
	models.MonitorTypeGroup:            "Group",
	models.MonitorTypeAgent:            "Agent",
	models.MonitorTypePush:             "Push",
	models.MonitorTypeSIP:              "SIP",
	models.MonitorTypeSyntheticAPI:     "Synthetic API",
	models.MonitorTypeSyntheticBrowser: "Synthetic Browser",
	models.MonitorTypeRedis:            "Redis",
	models.MonitorTypePostgres:         "PostgreSQL",
	models.MonitorTypeMySQL:            "MySQL",
	models.MonitorTypeMongoDB:          "MongoDB",
	models.MonitorTypeRabbitMQ:         "RabbitMQ",
	models.MonitorTypeTCP:              "TCP",
	models.MonitorTypeWebSocket:        "WebSocket",
	models.MonitorTypePrometheus:       "Prometheus",
	models.MonitorTypeDomain:           "Domain expiry",
	models.MonitorTypeUDP:              "UDP",
	models.MonitorTypeNTP:              "NTP",
	models.MonitorTypeSMTP:             "SMTP",
	models.MonitorTypeIMAP:             "IMAP",
	models.MonitorTypePOP3:             "POP3",
	models.MonitorTypeSSH:              "SSH",
	models.MonitorTypeMSSQL:            "SQL Server",
}

var typeBadges = map[models.MonitorType]string{
	models.MonitorTypeHTTP:             "HTTP",
	models.MonitorTypePing:             "PING",
	models.MonitorTypeDNS:              "DNS",
	models.MonitorTypeGRPC:             "gRPC",
	models.MonitorTypeGroup:            "GROUP",
	models.MonitorTypeAgent:            "AGENT",
	models.MonitorTypePush:             "PUSH",
	models.MonitorTypeSIP:              "SIP",
	models.MonitorTypeSyntheticAPI:     "API",
	models.MonitorTypeSyntheticBrowser: "E2E",
	models.MonitorTypeRedis:            "REDIS",
	models.MonitorTypePostgres:         "DB",
	models.MonitorTypeMySQL:            "DB",
	models.MonitorTypeMongoDB:          "DB",
	models.MonitorTypeRabbitMQ:         "MQ",
	models.MonitorTypeTCP:              "TCP",
	models.MonitorTypeWebSocket:        "WS",
	models.MonitorTypePrometheus:       "PROM",
	models.MonitorTypeDomain:           "DOMN",
	models.MonitorTypeUDP:              "UDP",
	models.MonitorTypeNTP:              "NTP",
	models.MonitorTypeSMTP:             "SMTP",
	models.MonitorTypeIMAP:             "IMAP",
	models.MonitorTypePOP3:             "POP3",
	models.MonitorTypeSSH:              "SSH",
	models.MonitorTypeMSSQL:            "DB",
}

func typeLabel(kind string) string {
	if label, ok := typeLabels[models.MonitorType(kind)]; ok {
		return label
	}
	return strings.ToUpper(kind)
}

func typeBadge(kind string) string {
	if badge, ok := typeBadges[models.MonitorType(kind)]; ok {
		return badge
	}
	return strings.ToUpper(kind)
}

func normalizeTheme(theme string) string {
	switch strings.ToLower(strings.TrimSpace(theme)) {
	case "light":
		return "light"
	default:
		return "dark"
	}
}

func averageBarPoints(history []barPoint) float64 {
	if len(history) == 0 {
		return -1
	}
	total := 0.0
	count := 0
	for _, point := range history {
		if point.Uptime < 0 {
			continue
		}
		total += point.Uptime
		count++
	}
	if count == 0 {
		return -1
	}
	return total / float64(count)
}

type barPoint struct {
	Label  string  `json:"label"`
	Uptime float64 `json:"uptime"`
}

func sliceToBarPoints[T interface {
	getLabel() string
	getUptime() float64
}](history []T) []barPoint {
	points := make([]barPoint, 0, len(history))
	for _, point := range history {
		points = append(points, barPoint{Label: point.getLabel(), Uptime: point.getUptime()})
	}
	return points
}

func (m MinuteUptime) getLabel() string   { return m.Time }
func (m MinuteUptime) getUptime() float64 { return m.Uptime }
func (h HourlyUptime) getLabel() string   { return h.Hour }
func (h HourlyUptime) getUptime() float64 { return h.Uptime }
func (d DailyUptime) getLabel() string    { return d.Date }
func (d DailyUptime) getUptime() float64  { return d.Uptime }

func trimDailyHistory(primary []DailyUptime, fallback []DailyUptime, limit int) []DailyUptime {
	history := primary
	if len(history) == 0 {
		history = fallback
	}
	if limit > 0 && len(history) > limit {
		return history[len(history)-limit:]
	}
	return history
}

func fixedStripPoints(points []barPoint, cells int) []barPoint {
	if cells <= 0 {
		return nil
	}
	if len(points) == 0 {
		filled := make([]barPoint, cells)
		for i := range filled {
			filled[i] = barPoint{Uptime: -1}
		}
		return filled
	}

	filled := make([]barPoint, 0, cells)
	for i := 0; i < cells; i++ {
		start := i * len(points) / cells
		end := (i + 1) * len(points) / cells
		if end <= start {
			end = start + 1
		}
		if start >= len(points) {
			start = len(points) - 1
		}
		if end > len(points) {
			end = len(points)
		}
		window := points[start:end]
		if len(window) == 0 {
			window = points[len(points)-1:]
		}

		label := strings.TrimSpace(window[0].Label)
		if len(window) > 1 {
			lastLabel := strings.TrimSpace(window[len(window)-1].Label)
			if lastLabel != "" && lastLabel != label {
				label = label + " - " + lastLabel
			}
		}
		filled = append(filled, barPoint{
			Label:  label,
			Uptime: averageBarPoints(window),
		})
	}
	return filled
}

func uptimeValue(value float64) string {
	if value < 0 {
		return "—"
	}
	return fmt.Sprintf("%.2f%%", value)
}

func mustJSON(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// withNoncePlaceholder trims operator-authored head/footer HTML and turns its
// literal {{cspNonce}} tokens into the nonce placeholder. That HTML is data,
// not template source, so the template function cannot expand inside it;
// the placeholder is then swapped per response like the template's own.
func withNoncePlaceholder(raw string) string {
	return strings.ReplaceAll(strings.TrimSpace(raw), statustemplate.NonceToken, statustemplate.NoncePlaceholder)
}
