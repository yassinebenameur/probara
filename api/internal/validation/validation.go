package validation

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/yassinebenameur/probara/api/internal/models"
	sharedmodels "github.com/yassinebenameur/probara/shared/models"
	"github.com/yassinebenameur/probara/shared/monitorstate"
	"github.com/yassinebenameur/probara/shared/notifications/plugin"
	"github.com/yassinebenameur/probara/shared/securityheaders"
	"github.com/yassinebenameur/probara/shared/statustemplate"
)

const (
	minIntervalSeconds = 10
	maxIntervalSeconds = 86400
)

var (
	slugRegex = regexp.MustCompile(`^[a-z0-9-]+$`)
)

// ValidateCreateIncident validates a manual incident creation request.
func ValidateCreateIncident(req *models.CreateIncidentRequest) error {
	if req == nil {
		return fmt.Errorf("request is required")
	}
	if strings.TrimSpace(req.Title) == "" {
		return fmt.Errorf("title is required")
	}
	if strings.TrimSpace(req.Summary) == "" {
		return fmt.Errorf("summary is required")
	}
	if err := validateIncidentSeverity(req.Severity, true); err != nil {
		return err
	}
	if err := validateUUIDString("owner user id", req.OwnerUserID, true); err != nil {
		return err
	}
	if err := validateUUIDString("alert id", req.AlertID, true); err != nil {
		return err
	}
	if err := validateUUIDString("monitor id", req.MonitorID, true); err != nil {
		return err
	}
	return nil
}

// ValidateIncidentStateTransition validates an incident state transition request.
func ValidateIncidentStateTransition(req *models.TransitionIncidentStateRequest) error {
	if req == nil {
		return fmt.Errorf("request is required")
	}
	switch req.State {
	case models.IncidentStateInvestigating, models.IncidentStateIdentified, models.IncidentStateMonitoring, models.IncidentStateResolved:
		return nil
	default:
		return fmt.Errorf("invalid incident state")
	}
}

// ValidateCreateIncidentTimelineEntry validates a timeline entry request.
func ValidateCreateIncidentTimelineEntry(req *models.CreateIncidentTimelineEntryRequest) error {
	if req == nil {
		return fmt.Errorf("request is required")
	}
	switch req.EntryType {
	case models.IncidentTimelineEntryTypeInternalNote, models.IncidentTimelineEntryTypePublicUpdate:
	default:
		return fmt.Errorf("invalid incident timeline entry type")
	}
	if strings.TrimSpace(req.Message) == "" {
		return fmt.Errorf("message is required")
	}
	return nil
}

// ValidateUpdateIncident validates a partial incident update request.
func ValidateUpdateIncident(req *models.UpdateIncidentRequest) error {
	if req == nil {
		return fmt.Errorf("request is required")
	}
	if req.Title != nil && strings.TrimSpace(*req.Title) == "" {
		return fmt.Errorf("title is required")
	}
	if req.Summary != nil && strings.TrimSpace(*req.Summary) == "" {
		return fmt.Errorf("summary is required")
	}
	if req.Severity != nil {
		if err := validateIncidentSeverity(*req.Severity, false); err != nil {
			return err
		}
	}
	if req.OwnerUserID != nil {
		if err := validateUUIDString("owner user id", *req.OwnerUserID, true); err != nil {
			return err
		}
	}
	return nil
}

func validateIncidentSeverity(severity models.IncidentSeverity, allowEmpty bool) error {
	value := string(severity)
	if value == "" {
		if allowEmpty {
			return nil
		}
		return fmt.Errorf("invalid incident severity")
	}

	if strings.TrimSpace(value) != value {
		return fmt.Errorf("invalid incident severity")
	}

	switch severity {
	case models.IncidentSeverityCritical, models.IncidentSeverityHigh, models.IncidentSeverityMedium, models.IncidentSeverityLow:
		return nil
	default:
		return fmt.Errorf("invalid incident severity")
	}
}

func validateUUIDString(fieldName, value string, allowEmpty bool) error {
	if value == "" {
		if allowEmpty {
			return nil
		}
		return fmt.Errorf("invalid %s", fieldName)
	}

	if strings.TrimSpace(value) != value {
		return fmt.Errorf("invalid %s", fieldName)
	}
	if _, err := uuid.Parse(value); err != nil {
		return fmt.Errorf("invalid %s", fieldName)
	}
	return nil
}

// activeCheckTypes are monitor types that require timeout validation
var activeCheckTypes = map[models.MonitorType]bool{
	models.MonitorTypePrometheus:       true,
	models.MonitorTypeHTTP:             true,
	models.MonitorTypePing:             true,
	models.MonitorTypeSIP:              true,
	models.MonitorTypeDNS:              true,
	models.MonitorTypeGRPC:             true,
	models.MonitorTypeSyntheticAPI:     true,
	models.MonitorTypeSyntheticBrowser: true,
	models.MonitorTypeRedis:            true,
	models.MonitorTypePostgres:         true,
	models.MonitorTypeMongoDB:          true,
	models.MonitorTypeRabbitMQ:         true,
	models.MonitorTypeTCP:              true,
	models.MonitorTypeMySQL:            true,
	models.MonitorTypeWebSocket:        true,
	models.MonitorTypeDomain:           true,
	models.MonitorTypeUDP:              true,
	models.MonitorTypeNTP:              true,
	models.MonitorTypeSMTP:             true,
	models.MonitorTypeIMAP:             true,
	models.MonitorTypePOP3:             true,
	models.MonitorTypeSSH:              true,
	models.MonitorTypeMSSQL:            true,
}

// IsActiveCheckType reports whether the monitor type is actively scheduled by
// the platform (as opposed to passive types like push/agent/group) and
// therefore requires timeout validation.
func IsActiveCheckType(monitorType models.MonitorType) bool {
	return activeCheckTypes[monitorType]
}

// ValidateMonitor validates a CreateMonitorRequest
func ValidateMonitor(req *models.CreateMonitorRequest) error {
	return ValidateMonitorWithRegistry(req, DefaultRegistry)
}

// ValidateMonitorWithRegistry validates a CreateMonitorRequest using a custom registry
func ValidateMonitorWithRegistry(req *models.CreateMonitorRequest, registry *ValidatorRegistry) error {
	if req.Name == "" {
		return fmt.Errorf("name is required")
	}
	if req.Key != nil {
		if err := ValidateMonitorKey(*req.Key); err != nil {
			return err
		}
	}

	// Validate type using registry
	if !registry.Has(req.Type) {
		return fmt.Errorf("unknown monitor type: %s", req.Type)
	}

	// Validate config is present
	if len(req.Config) == 0 {
		return fmt.Errorf("config is required")
	}

	// Validate type-specific config using registry
	if err := registry.Validate(req.Type, req.Config); err != nil {
		return fmt.Errorf("%s config validation failed: %w", req.Type, err)
	}

	if req.IntervalSeconds < minIntervalSeconds || req.IntervalSeconds > maxIntervalSeconds {
		return fmt.Errorf("interval_seconds must be between %d and %d", minIntervalSeconds, maxIntervalSeconds)
	}

	// Timeout validation only applies to active check types (HTTP, Ping)
	if activeCheckTypes[req.Type] {
		if req.TimeoutSeconds <= 0 {
			return fmt.Errorf("timeout_seconds must be greater than 0")
		}

		if req.TimeoutSeconds >= req.IntervalSeconds {
			return fmt.Errorf("timeout_seconds must be less than interval_seconds")
		}
	}

	if err := registry.ValidateSchedule(req.Type, req.Config, req.IntervalSeconds, req.TimeoutSeconds); err != nil {
		return err
	}

	if err := ValidateMonitorNotificationFields(req.ConsecutiveFailuresThreshold, req.NotificationMode, req.MemberAlertRollup, req.NotificationChannels); err != nil {
		return err
	}
	if err := ValidateRecoveryThreshold(req.RecoveryThreshold); err != nil {
		return err
	}
	if err := ValidateDependencySuppression(req.DependencySuppression); err != nil {
		return err
	}

	if err := ValidateMonitorLocationFields(req.Type, req.LocationIDs, req.LocationQuorum); err != nil {
		return err
	}
	if req.Type == models.MonitorTypeDomain {
		threshold := 2 // the create default (services/monitors)
		if req.ConsecutiveFailuresThreshold != nil {
			threshold = *req.ConsecutiveFailuresThreshold
		}
		if err := sharedmodels.ValidateDomainMonitorRules(threshold, len(req.LocationIDs)); err != nil {
			return err
		}
	}

	return nil
}

// ValidateMonitorUpdate validates an UpdateMonitorRequest
func ValidateMonitorUpdate(req *models.UpdateMonitorRequest, existingMonitor *models.Monitor) error {
	return ValidateMonitorUpdateWithRegistry(req, existingMonitor, DefaultRegistry)
}

// ValidateMonitorUpdateWithRegistry validates an UpdateMonitorRequest using a custom registry
func ValidateMonitorUpdateWithRegistry(req *models.UpdateMonitorRequest, existingMonitor *models.Monitor, registry *ValidatorRegistry) error {
	// "" removes the key; anything else must be a valid key.
	if req.Key != nil && *req.Key != "" {
		if err := ValidateMonitorKey(*req.Key); err != nil {
			return err
		}
	}

	// Validate type if being updated
	if req.Type != nil {
		if !registry.Has(*req.Type) {
			return fmt.Errorf("unknown monitor type: %s", *req.Type)
		}
	}

	// Validate config if being updated
	if len(req.Config) > 0 {
		monitorType := existingMonitor.Type
		if req.Type != nil {
			monitorType = *req.Type
		}

		if err := registry.Validate(monitorType, req.Config); err != nil {
			return fmt.Errorf("%s config validation failed: %w", monitorType, err)
		}
	}

	if req.IntervalSeconds != nil {
		if *req.IntervalSeconds < minIntervalSeconds || *req.IntervalSeconds > maxIntervalSeconds {
			return fmt.Errorf("interval_seconds must be between %d and %d", minIntervalSeconds, maxIntervalSeconds)
		}
	}

	if err := validateEffectiveSchedule(req, existingMonitor, registry); err != nil {
		return err
	}

	// Determine the monitor type
	monitorType := existingMonitor.Type
	if req.Type != nil {
		monitorType = *req.Type
	}

	// Timeout validation only applies to active check types
	if activeCheckTypes[monitorType] {
		if req.TimeoutSeconds != nil {
			if *req.TimeoutSeconds <= 0 {
				return fmt.Errorf("timeout_seconds must be greater than 0")
			}
		}

		// If both interval and timeout are being updated
		if req.IntervalSeconds != nil && req.TimeoutSeconds != nil {
			if *req.TimeoutSeconds >= *req.IntervalSeconds {
				return fmt.Errorf("timeout_seconds must be less than interval_seconds")
			}
		}

		// If only timeout is being updated
		if req.TimeoutSeconds != nil && req.IntervalSeconds == nil {
			if *req.TimeoutSeconds >= existingMonitor.IntervalSeconds {
				return fmt.Errorf("timeout_seconds must be less than interval_seconds")
			}
		}

		// If only interval is being updated
		if req.IntervalSeconds != nil && req.TimeoutSeconds == nil {
			if existingMonitor.TimeoutSeconds >= *req.IntervalSeconds {
				return fmt.Errorf("timeout_seconds must be less than interval_seconds")
			}
		}
	}

	if err := ValidateMonitorNotificationFields(req.ConsecutiveFailuresThreshold, req.NotificationMode, req.MemberAlertRollup, req.NotificationChannels); err != nil {
		return err
	}
	if err := ValidateRecoveryThreshold(req.RecoveryThreshold); err != nil {
		return err
	}
	if err := ValidateDependencySuppression(req.DependencySuppression); err != nil {
		return err
	}

	var locationIDs []string
	if req.LocationIDs != nil {
		locationIDs = *req.LocationIDs
	}
	if req.LocationIDs != nil || req.LocationQuorum != nil {
		if err := ValidateMonitorLocationFields(monitorType, locationIDs, req.LocationQuorum); err != nil {
			return err
		}
	}
	if monitorType == models.MonitorTypeDomain {
		// The monitor as it will be: a PATCH of the type alone must not
		// keep another type's threshold of 1 or its several locations.
		threshold := existingMonitor.ConsecutiveFailuresThreshold
		if req.ConsecutiveFailuresThreshold != nil {
			threshold = *req.ConsecutiveFailuresThreshold
		}
		locations := len(existingMonitor.LocationIDs)
		if req.LocationIDs != nil {
			locations = len(locationIDs)
		}
		if err := sharedmodels.ValidateDomainMonitorRules(threshold, locations); err != nil {
			return err
		}
	}

	return nil
}

// validateEffectiveSchedule checks the monitor as it will be after the update.
// The config validator above only runs when the request carries a config, so
// a PATCH of the interval, the timeout or the type alone would otherwise skip
// every rule that ties the schedule to the config. Whenever any of the four
// is in the request, the effective (type, config, interval, timeout) — each
// from the request, else the existing monitor — goes through the type's
// schedule rules (ScheduleAwareValidator).
//
// It also refuses to turn a monitor into or out of a SIP test call: an
// INVITE's latency_ms and anomaly baseline mean something else than an
// OPTIONS or REGISTER probe's, and one PATCH must not turn a free probe into
// a billed call. Changing the class means creating a new monitor. Both reads
// are of non-secret fields, so the existing monitor's masked config answers
// the same as the stored one.
func validateEffectiveSchedule(req *models.UpdateMonitorRequest, existing *models.Monitor, registry *ValidatorRegistry) error {
	if req.Type == nil && len(req.Config) == 0 && req.IntervalSeconds == nil && req.TimeoutSeconds == nil {
		return nil
	}
	monitorType := existing.Type
	if req.Type != nil {
		monitorType = *req.Type
	}
	config := existing.Config
	if len(req.Config) > 0 {
		config = req.Config
	}
	interval := existing.IntervalSeconds
	if req.IntervalSeconds != nil {
		interval = *req.IntervalSeconds
	}
	timeout := existing.TimeoutSeconds
	if req.TimeoutSeconds != nil {
		timeout = *req.TimeoutSeconds
	}

	wasCall := sharedmodels.IsSIPCallConfig(string(existing.Type), existing.Config)
	isCall := sharedmodels.IsSIPCallConfig(string(monitorType), config)
	if wasCall != isCall {
		return fmt.Errorf("a SIP monitor cannot switch between a test call (INVITE) and an OPTIONS/REGISTER probe, or change type to or from a test call: create a new monitor")
	}

	if !registry.Has(monitorType) {
		return nil // reported by the type check
	}
	// A config change was validated above; this pass is for its schedule.
	return registry.ValidateSchedule(monitorType, config, interval, timeout)
}

// ValidateMonitorLocationFields validates private-location selection: only
// active check types can be pinned to locations (group/agent/push never run
// on workers), IDs must be UUIDs, and the quorum must be sane. Quorum
// clamping to the selection size happens in the service.
func ValidateMonitorLocationFields(monitorType models.MonitorType, locationIDs []string, quorum *int) error {
	if len(locationIDs) > 0 && !activeCheckTypes[monitorType] {
		return fmt.Errorf("locations cannot be set on %s monitors", monitorType)
	}
	for _, id := range locationIDs {
		if id == "" {
			continue
		}
		if _, err := uuid.Parse(id); err != nil {
			return fmt.Errorf("invalid location_id %q", id)
		}
	}
	if quorum != nil && *quorum < 1 {
		return fmt.Errorf("location_quorum must be at least 1")
	}
	return nil
}

// ValidateDependencySuppression validates a monitor's dependency_suppression
// override: 'inherit' follows the workspace setting, 'on' / 'off' force it.
func ValidateDependencySuppression(value *string) error {
	if value == nil {
		return nil
	}
	switch *value {
	case "inherit", "on", "off":
		return nil
	}
	return fmt.Errorf("dependency_suppression must be 'inherit', 'on' or 'off'")
}

// ValidateRecoveryThreshold validates recovery_threshold, the passing checks
// in a row a down monitor needs before it is up again (S-T7).
func ValidateRecoveryThreshold(threshold *int) error {
	if threshold != nil && (*threshold < monitorstate.MinRecoveryThreshold || *threshold > monitorstate.MaxRecoveryThreshold) {
		return fmt.Errorf("recovery_threshold must be between %d and %d", monitorstate.MinRecoveryThreshold, monitorstate.MaxRecoveryThreshold)
	}
	return nil
}

// ValidateMonitorNotificationFields validates the notification-routing fields that can be set
// on both CreateMonitorRequest and UpdateMonitorRequest (spec §7.4).
func ValidateMonitorNotificationFields(threshold *int, mode *string, rollup *string, channels []models.MonitorChannelAssignment) error {
	if threshold != nil && (*threshold < 1 || *threshold > 10) {
		return fmt.Errorf("consecutive_failures_threshold must be between 1 and 10")
	}
	if mode != nil && *mode != "default" && *mode != "custom" {
		return fmt.Errorf("notification_mode must be 'default' or 'custom'")
	}
	if rollup != nil && *rollup != "per_monitor" && *rollup != "group" {
		return fmt.Errorf("member_alert_rollup must be 'per_monitor' or 'group'")
	}
	for _, c := range channels {
		if _, err := uuid.Parse(c.ChannelID); err != nil {
			return fmt.Errorf("invalid channel_id %q", c.ChannelID)
		}
		if c.DelaySeconds < 0 {
			return fmt.Errorf("delay_seconds must be >= 0")
		}
	}
	return nil
}

// ValidateStatusPage validates a CreateStatusPageRequest
func ValidateStatusPage(req *models.CreateStatusPageRequest) error {
	if req.Slug == "" {
		return fmt.Errorf("slug is required")
	}

	if !slugRegex.MatchString(req.Slug) {
		return fmt.Errorf("slug must contain only lowercase letters, numbers, and hyphens")
	}

	if req.Title == "" {
		return fmt.Errorf("title is required")
	}

	if req.PrimaryColor != nil && !isValidColor(*req.PrimaryColor) {
		return fmt.Errorf("primary_color must be a valid hex color (e.g., #1e90ff)")
	}

	if req.SecondaryColor != nil && !isValidColor(*req.SecondaryColor) {
		return fmt.Errorf("secondary_color must be a valid hex color (e.g., #ffffff)")
	}

	if err := validateStatusPageSettings(req.Settings); err != nil {
		return err
	}

	if err := validateStatusPageDisplayNames(req.MonitorDisplayNames); err != nil {
		return err
	}

	if err := validateStatusPageSections(req.Sections); err != nil {
		return err
	}

	if err := validateStatusPageAccess(req.Visibility, req.Password); err != nil {
		return err
	}

	return nil
}

// ValidateStatusPageUpdate validates an UpdateStatusPageRequest
func ValidateStatusPageUpdate(req *models.UpdateStatusPageRequest) error {
	if req.Slug != nil {
		if !slugRegex.MatchString(*req.Slug) {
			return fmt.Errorf("slug must contain only lowercase letters, numbers, and hyphens")
		}
	}

	if req.PrimaryColor != nil && !isValidColor(*req.PrimaryColor) {
		return fmt.Errorf("primary_color must be a valid hex color (e.g., #1e90ff)")
	}

	if req.SecondaryColor != nil && !isValidColor(*req.SecondaryColor) {
		return fmt.Errorf("secondary_color must be a valid hex color (e.g., #ffffff)")
	}

	if err := validateStatusPageSettings(req.Settings); err != nil {
		return err
	}

	if req.MonitorDisplayNames != nil {
		if err := validateStatusPageDisplayNames(*req.MonitorDisplayNames); err != nil {
			return err
		}
	}

	if req.Sections != nil {
		if err := validateStatusPageSections(*req.Sections); err != nil {
			return err
		}
	}

	if err := validateStatusPageAccess(req.Visibility, req.Password); err != nil {
		return err
	}

	return nil
}

func isValidColor(color string) bool {
	hexRegex := regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
	return hexRegex.MatchString(color)
}

func validateStatusPageSettings(settings *models.StatusPageSettings) error {
	if settings == nil {
		return nil
	}
	if settings.FooterText != nil {
		if len(*settings.FooterText) > 250 {
			return fmt.Errorf("footer_text must be 250 characters or less")
		}
	}
	if settings.DefaultTheme != nil {
		switch strings.ToLower(strings.TrimSpace(*settings.DefaultTheme)) {
		case "dark", "light":
		default:
			return fmt.Errorf("default_theme must be either dark or light")
		}
	}
	if settings.CustomCSS != nil && len(*settings.CustomCSS) > 128*1024 {
		return fmt.Errorf("custom_css must be 128KB or less")
	}
	if settings.CustomHeadHTML != nil && len(*settings.CustomHeadHTML) > 64*1024 {
		return fmt.Errorf("custom_head_html must be 64KB or less")
	}
	if settings.CustomFooterHTML != nil && len(*settings.CustomFooterHTML) > 64*1024 {
		return fmt.Errorf("custom_footer_html must be 64KB or less")
	}
	if settings.CSPMode != nil {
		if _, ok := securityheaders.ParseCSPMode(*settings.CSPMode); !ok {
			return fmt.Errorf("csp_mode must be strict, compatible, off, or empty for automatic")
		}
	}
	if settings.Template != nil {
		if _, ok := statustemplate.LookupBuiltin(*settings.Template); !ok {
			return fmt.Errorf("template must be one of: %s", strings.Join(statustemplate.BuiltinNames(), ", "))
		}
	}
	if settings.SEOTitle != nil && utf8.RuneCountInString(strings.TrimSpace(*settings.SEOTitle)) > models.MaxSEOTitleLength {
		return fmt.Errorf("seo_title must be %d characters or less", models.MaxSEOTitleLength)
	}
	if settings.SEODescription != nil && utf8.RuneCountInString(strings.TrimSpace(*settings.SEODescription)) > models.MaxSEODescriptionLength {
		return fmt.Errorf("seo_description must be %d characters or less", models.MaxSEODescriptionLength)
	}
	return nil
}

func validateStatusPageDisplayNames(displayNames map[string]string) error {
	for idStr, name := range displayNames {
		if _, err := uuid.Parse(idStr); err != nil {
			return fmt.Errorf("monitor_display_names contains invalid monitor id: %s", idStr)
		}
		if len(strings.TrimSpace(name)) > 80 {
			return fmt.Errorf("monitor_display_names display name must be 80 characters or less")
		}
	}
	return nil
}

func validateStatusPageSections(sections []models.StatusPageSection) error {
	seenMonitorIDs := make(map[string]struct{})
	for _, section := range sections {
		title := strings.TrimSpace(section.Title)
		if title == "" {
			return fmt.Errorf("section title is required")
		}
		if len(title) > 80 {
			return fmt.Errorf("section title must be 80 characters or less")
		}

		for _, monitor := range section.Monitors {
			idStr := strings.TrimSpace(monitor.MonitorID)
			if idStr == "" {
				return fmt.Errorf("section monitor_id is required")
			}
			if _, err := uuid.Parse(idStr); err != nil {
				return fmt.Errorf("sections contains invalid monitor id: %s", idStr)
			}
			if _, exists := seenMonitorIDs[idStr]; exists {
				return fmt.Errorf("monitor %s appears in more than one section", idStr)
			}
			seenMonitorIDs[idStr] = struct{}{}
			if monitor.DisplayName != nil && len(strings.TrimSpace(*monitor.DisplayName)) > 80 {
				return fmt.Errorf("section display name must be 80 characters or less")
			}
		}
	}
	return nil
}

// ValidateAlertChannel validates a CreateAlertChannelRequest by delegating
// the type-specific config check to the registered plugin.
func ValidateAlertChannel(req *models.CreateAlertChannelRequest) error {
	if strings.TrimSpace(req.Name) == "" {
		return fmt.Errorf("name is required")
	}
	if req.Type == "" {
		return fmt.Errorf("type is required")
	}

	p, ok := plugin.DefaultRegistry.Get(string(req.Type))
	if !ok {
		return fmt.Errorf("invalid alert channel type: %s", req.Type)
	}

	if len(req.Config) == 0 {
		return fmt.Errorf("config is required")
	}

	return p.Validate(req.Config)
}

// ValidateAlertChannelUpdate validates an UpdateAlertChannelRequest
func ValidateAlertChannelUpdate(req *models.UpdateAlertChannelRequest) error {
	if req.Name != nil && strings.TrimSpace(*req.Name) == "" {
		return fmt.Errorf("name cannot be empty")
	}

	if len(req.Config) > 0 {
		var tmp map[string]interface{}
		if err := json.Unmarshal(req.Config, &tmp); err != nil {
			return fmt.Errorf("invalid config: %w", err)
		}
	}

	return nil
}

// ValidateTenantDataRetentionDays validates tenant data retention settings.
func ValidateTenantDataRetentionDays(days int) error {
	if days == models.DataRetentionUnlimited {
		return nil
	}
	if days < models.MinDataRetentionDays || days > models.MaxDataRetentionDays {
		return fmt.Errorf(
			"data_retention_days must be 0 or between %d and %d",
			models.MinDataRetentionDays,
			models.MaxDataRetentionDays,
		)
	}
	return nil
}
