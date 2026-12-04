// quota_gate.go is the tenant-level quota rate-limit checkpoint (Phase 3,
// docs/design/tenant-quota-policy.md): a HandlerService decorator that the
// assembly layer wraps outside the translation facade (REST / realtime auto-
// translation / historical batch annotation / voice channels all pass the
// gate). The tenant comes from the authenticated ctx (platformauth);
// tenant-free (internal/unauthenticated paths) is silently skipped; limits
// resolve per tenant via QuotaLimitSource (system default + tenant/workspace
// overrides, docs/design/tenant-quota-policy.md §4). Accounting storage is a
// Redis fixed window (platform/quotameter, window anchor inside the key), and
// a meter fault fails open — the protection face must never kill the
// translation main path.
package delivery

import (
	"context"
	"errors"

	platformauth "servify/apps/server/internal/platform/auth"

	"github.com/sirupsen/logrus"
)

// QuotaUnit is the accounting unit (aligned with the
// config translation.quota.unit setting).
const (
	QuotaUnitRequests = "requests"
	QuotaUnitTokens   = "tokens"
)

// ParseQuotaUnit validates the accounting unit string (fail-fast entry
// point at assembly time).
func ParseQuotaUnit(s string) (string, error) {
	switch s {
	case QuotaUnitRequests, QuotaUnitTokens:
		return s, nil
	default:
		return "", errors.New("invalid quota unit (want requests|tokens)")
	}
}

// ErrTranslationQuotaExceeded: the tenant's current window quota is
// exhausted (the handler maps 429).
var ErrTranslationQuotaExceeded = errors.New("translation quota exceeded for tenant window")

// ErrTranslationQuotaUsageUnavailable means the configured token budget cannot
// safely meter a non-empty batch call, so the gate refuses it before execution.
var ErrTranslationQuotaUsageUnavailable = errors.New("translation token quota cannot meter batch usage")

// QuotaMeter is the accounting port (quotameter.Meter satisfies it
// structurally; tests can stub it).
type QuotaMeter interface {
	Usage(ctx context.Context, scope string) (int64, error)
	Add(ctx context.Context, scope string, amount int64) (int64, error)
}

// QuotaLimitSource is the runtime limit-resolution port (the assembly layer
// injects configscope resolution: system default + tenant/workspace overrides,
// with the tenant identity taken from the ctx). Nil means a static system
// limit.
type QuotaLimitSource func(ctx context.Context) int64

// quotaGate decorates any HandlerService: a fixed-window quota keyed by the
// ctx tenant.
type quotaGate struct {
	next     HandlerService
	meter    QuotaMeter
	limit    int64
	unit     string
	logger   *logrus.Logger
	limitSrc QuotaLimitSource
}

// Compile-time port satisfaction checks.
var _ HandlerService = (*quotaGate)(nil)

// NewQuotaGateWithLimitSource decorates next (unit/limit/window are validated
// by the assembly layer before injection; limitSrc is the tenant-override
// resolver and may be nil to use the static limit; a nil logger uses the
// standard logger). When next or meter is nil there is no decoration (the
// assembly layer skips the quota face).
func NewQuotaGateWithLimitSource(next HandlerService, meter QuotaMeter, limit int64, unit string, limitSrc QuotaLimitSource, logger *logrus.Logger) HandlerService {
	if next == nil || meter == nil {
		return next
	}
	if logger == nil {
		logger = logrus.StandardLogger()
	}
	return &quotaGate{next: next, meter: meter, limit: limit, unit: unit, logger: logger, limitSrc: limitSrc}
}

// NewQuotaGate is the convenience constructor for a static system limit
// (no tenant-override resolver).
func NewQuotaGate(next HandlerService, meter QuotaMeter, limit int64, unit string, logger *logrus.Logger) HandlerService {
	return NewQuotaGateWithLimitSource(next, meter, limit, unit, nil, logger)
}

// limitFor resolves this call's limit: a <=0 from the resolver falls back to
// the static limit (unset overrides and resolution failures alike are guarded
// by the system default, so a failed override read never mis-rejects
// service).
func (g *quotaGate) limitFor(ctx context.Context) int64 {
	if g.limitSrc == nil {
		return g.limit
	}
	if source := g.limitSrc(ctx); source > 0 {
		return source
	}
	return g.limit
}

// Translate gating semantics:
//   - requests: atomically +1 before comparing (a rejected call still occupies
//     the window — once the window is exhausted the whole window 429s anyway,
//     so conservative counting is harmless and avoids a check-then-act race);
//   - tokens: check usage first (reject at ≥limit), then account by
//     TokenUsage.TotalTokens on success (no accounting when the provider
//     returns no usage). This is a soft threshold rather than a hard budget:
//     concurrent calls plus this call's own usage may push the cumulative
//     value past the limit.
//
// A meter error always fails open (pass + Warn log).
func (g *quotaGate) Translate(ctx context.Context, cmd TranslateCommand) (TranslateResult, error) {
	tenant := platformauth.TenantIDFromContext(ctx)
	if tenant == "" {
		return g.next.Translate(ctx, cmd)
	}
	limit := g.limitFor(ctx)
	if g.unit == QuotaUnitRequests {
		total, err := g.meter.Add(ctx, tenant, 1)
		if err != nil {
			g.logger.Warnf("translation quota meter failed (fail-open): %v", err)
		} else if total > limit {
			return TranslateResult{}, ErrTranslationQuotaExceeded
		}
		return g.next.Translate(ctx, cmd)
	}
	used, err := g.meter.Usage(ctx, tenant)
	if err != nil {
		g.logger.Warnf("translation quota meter failed (fail-open): %v", err)
		return g.next.Translate(ctx, cmd)
	}
	if used >= limit {
		return TranslateResult{}, ErrTranslationQuotaExceeded
	}
	res, err := g.next.Translate(ctx, cmd)
	if err != nil {
		return res, err
	}
	if res.TokenUsage != nil && res.TokenUsage.TotalTokens > 0 {
		if _, mErr := g.meter.Add(ctx, tenant, int64(res.TokenUsage.TotalTokens)); mErr != nil {
			g.logger.Warnf("translation quota meter record failed (fail-open): %v", mErr)
		}
	}
	return res, nil
}

// BatchTranslate gating semantics: the requests unit is +1 per call (API call
// count is metered, not segment count); a non-empty tokens batch is rejected
// because its result carries no TokenUsage surface, avoiding a soft-threshold
// bypass. An empty batch makes no provider call and passes through directly.
func (g *quotaGate) BatchTranslate(ctx context.Context, cmd BatchTranslateCommand) (BatchTranslateResult, error) {
	tenant := platformauth.TenantIDFromContext(ctx)
	if tenant == "" {
		return g.next.BatchTranslate(ctx, cmd)
	}
	if g.unit == QuotaUnitTokens && len(cmd.Texts) > 0 {
		return BatchTranslateResult{}, ErrTranslationQuotaUsageUnavailable
	}
	limit := g.limitFor(ctx)
	if g.unit == QuotaUnitRequests {
		total, err := g.meter.Add(ctx, tenant, 1)
		if err != nil {
			g.logger.Warnf("translation quota meter failed (fail-open): %v", err)
		} else if total > limit {
			return BatchTranslateResult{}, ErrTranslationQuotaExceeded
		}
		return g.next.BatchTranslate(ctx, cmd)
	}
	return g.next.BatchTranslate(ctx, cmd)
}
