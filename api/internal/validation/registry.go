package validation

import (
	"encoding/json"
	"fmt"
	"sync"

	"github.com/yassinebenameur/probara/api/internal/models"
)

// ConfigValidator defines the interface for monitor config validation
type ConfigValidator interface {
	ValidateConfig(config json.RawMessage) error
}

// ScheduleAwareValidator is implemented by validators whose config bounds the
// monitor's schedule (a SIP test call places a real call per check, so it
// sets an interval floor and a timeout cap). The registry calls it on create
// and on every update that changes the type, config, interval or timeout,
// with the effective values after the update.
type ScheduleAwareValidator interface {
	ValidateSchedule(config json.RawMessage, intervalSeconds, timeoutSeconds int) error
}

// ValidatorRegistry manages registered validators for different monitor types
type ValidatorRegistry struct {
	validators map[models.MonitorType]ConfigValidator
	mu         sync.RWMutex
}

// NewValidatorRegistry creates a new validator registry
func NewValidatorRegistry() *ValidatorRegistry {
	return &ValidatorRegistry{
		validators: make(map[models.MonitorType]ConfigValidator),
	}
}

// Register adds a validator for a specific monitor type
func (r *ValidatorRegistry) Register(monitorType models.MonitorType, validator ConfigValidator) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.validators[monitorType] = validator
}

// Validate validates a config for a specific monitor type
func (r *ValidatorRegistry) Validate(monitorType models.MonitorType, config json.RawMessage) error {
	r.mu.RLock()
	defer r.mu.RUnlock()

	validator, ok := r.validators[monitorType]
	if !ok {
		return fmt.Errorf("unknown monitor type: %s", monitorType)
	}
	if err := validateSecretKeySpelling(monitorType, config); err != nil {
		return err
	}
	if err := rejectTLSExpiryThreshold(monitorType, config); err != nil {
		return err
	}
	return validator.ValidateConfig(config)
}

// ValidateSchedule applies the type's schedule rules (ScheduleAwareValidator)
// to a config; types without any pass.
func (r *ValidatorRegistry) ValidateSchedule(monitorType models.MonitorType, config json.RawMessage, intervalSeconds, timeoutSeconds int) error {
	r.mu.RLock()
	validator, ok := r.validators[monitorType]
	r.mu.RUnlock()
	if !ok {
		return fmt.Errorf("unknown monitor type: %s", monitorType)
	}
	if scheduled, ok := validator.(ScheduleAwareValidator); ok {
		return scheduled.ValidateSchedule(config, intervalSeconds, timeoutSeconds)
	}
	return nil
}

// Has checks if a validator is registered for a monitor type
func (r *ValidatorRegistry) Has(monitorType models.MonitorType) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.validators[monitorType]
	return ok
}

// Types returns all registered monitor types
func (r *ValidatorRegistry) Types() []models.MonitorType {
	r.mu.RLock()
	defer r.mu.RUnlock()

	types := make([]models.MonitorType, 0, len(r.validators))
	for t := range r.validators {
		types = append(types, t)
	}
	return types
}

// DefaultRegistry is the global validator registry with default validators
var DefaultRegistry *ValidatorRegistry

func init() {
	DefaultRegistry = NewDefaultValidatorRegistry()
}

// NewDefaultValidatorRegistry creates a registry with default validators
func NewDefaultValidatorRegistry() *ValidatorRegistry {
	registry := NewValidatorRegistry()

	// Register default validators
	registry.Register(models.MonitorTypePrometheus, &PrometheusConfigValidator{})
	registry.Register(models.MonitorTypeHTTP, &HTTPConfigValidator{})
	registry.Register(models.MonitorTypePing, &PingConfigValidator{})
	registry.Register(models.MonitorTypeDNS, &DNSConfigValidator{})
	registry.Register(models.MonitorTypeGRPC, &GRPCConfigValidator{})
	registry.Register(models.MonitorTypeGroup, &GroupConfigValidator{})
	registry.Register(models.MonitorTypeAgent, &AgentConfigValidator{})
	registry.Register(models.MonitorTypePush, &PushConfigValidator{})
	registry.Register(models.MonitorTypeSIP, &SIPConfigValidator{})
	registry.Register(models.MonitorTypeSyntheticAPI, &SyntheticAPIConfigValidator{})
	registry.Register(models.MonitorTypeSyntheticBrowser, &SyntheticBrowserConfigValidator{})
	registry.Register(models.MonitorTypeRedis, &RedisConfigValidator{})
	registry.Register(models.MonitorTypePostgres, &PostgresConfigValidator{})
	registry.Register(models.MonitorTypeMongoDB, &MongoDBConfigValidator{})
	registry.Register(models.MonitorTypeRabbitMQ, &RabbitMQConfigValidator{})
	registry.Register(models.MonitorTypeTCP, &TCPConfigValidator{})
	registry.Register(models.MonitorTypeMySQL, &MySQLConfigValidator{})
	registry.Register(models.MonitorTypeWebSocket, &WebSocketConfigValidator{})
	registry.Register(models.MonitorTypeDomain, &DomainConfigValidator{})
	registry.Register(models.MonitorTypeUDP, &UDPConfigValidator{})
	registry.Register(models.MonitorTypeNTP, &NTPConfigValidator{})
	registry.Register(models.MonitorTypeSMTP, &SMTPConfigValidator{})
	registry.Register(models.MonitorTypeIMAP, &IMAPConfigValidator{})
	registry.Register(models.MonitorTypePOP3, &POP3ConfigValidator{})
	registry.Register(models.MonitorTypeSSH, &SSHConfigValidator{})
	registry.Register(models.MonitorTypeMSSQL, &MSSQLConfigValidator{})

	return registry
}
