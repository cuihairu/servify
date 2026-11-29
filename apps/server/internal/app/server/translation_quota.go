// translation_quota.go tenant-level translation quota facade assembly (Phase 3,
// docs/design/tenant-quota-policy.md): enabled=false zero behavior (returns the original facade);
// enabled=true wraps another QuotaGate layer outside the translation facade (Redis fixed-window metering, meter
// failure fail-open); unit/window/limit and redis availability are fail-fast validated here
// (config.Validate has no enum validation precedent; gate at assembly time). Limits are resolved per ctx tenant via
// configscope (system default + tenant/workspace overrides; when db is nil only system values are used).
package server

import (
	"errors"
	"fmt"

	"servify/apps/server/internal/config"
	translationdelivery "servify/apps/server/internal/modules/translation/delivery"
	"servify/apps/server/internal/platform/configscope"
	"servify/apps/server/internal/platform/quotameter"

	"github.com/redis/go-redis/v9"
	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// buildTranslationQuotaGate constructs the quota facade from config: when quota is off, return next unchanged;
// when next is nil, also return unchanged (deployment forms without translation assembled). Returned errors happen only
// when enabled=true and the config is illegal / redis is missing (startup-failure rule).
func buildTranslationQuotaGate(cfg *config.Config, db *gorm.DB, redisClient *redis.Client, next translationdelivery.HandlerService, logger *logrus.Logger) (translationdelivery.HandlerService, error) {
	if cfg == nil || !cfg.Translation.Quota.Enabled || next == nil {
		return next, nil
	}
	q := cfg.Translation.Quota
	unit, err := translationdelivery.ParseQuotaUnit(q.Unit)
	if err != nil {
		return nil, fmt.Errorf("translation.quota.unit: %w", err)
	}
	window, err := quotameter.ParseWindow(q.Window)
	if err != nil {
		return nil, fmt.Errorf("translation.quota.window: %w", err)
	}
	if q.Limit <= 0 {
		return nil, fmt.Errorf("translation.quota.limit must be positive, got %d", q.Limit)
	}
	if redisClient == nil {
		return nil, errors.New("translation.quota.enabled requires redis (config event_bus.provider=redis)")
	}
	// window was validated via ParseWindow above and redis non-nil was checked, so both failure conditions of
	// quotameter.New (illegal window / nil client) are pre-excluded; no repeated error checks here.
	meter, _ := quotameter.New(redisClient, "translation", window)
	return translationdelivery.NewQuotaGateWithLimitSource(next, meter, q.Limit, unit, newTranslationQuotaLimitSource(cfg, db), logger), nil
}

// newTranslationQuotaLimitSource constructs the per-request limit resolver (tenant/workspace override layer,
// tenant and workspace identity taken from ctx). Returns nil when db is nil — the deployment form has no main DB,
// quota is gated only by the system default limits.
func newTranslationQuotaLimitSource(cfg *config.Config, db *gorm.DB) translationdelivery.QuotaLimitSource {
	if db == nil {
		return nil
	}
	resolver := configscope.NewResolver(cfg,
		configscope.WithTenantTranslationQuotaProvider(configscope.NewGormTenantConfigProvider(db)),
		configscope.WithWorkspaceTranslationQuotaProvider(configscope.NewGormWorkspaceConfigProvider(db)),
	)
	return resolver.ResolveTranslationQuotaLimit
}
