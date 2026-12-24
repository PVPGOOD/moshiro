package system

import (
	"context"
	"database/sql"
	"net/http"
	"sync/atomic"
)

// Service coordinates system lifecycle state, one-time claim verification,
// and cross-origin request protection.
type Service struct {
	store Store
	claim Claim
	guard *OriginGuard
	state atomic.Value
}

func Open(ctx context.Context, db *sql.DB, allowLocal bool) (*Service, error) {
	store := Store{db: db}
	if err := store.EnsureDefault(ctx); err != nil {
		return nil, err
	}
	st, err := store.Load(ctx)
	if err != nil {
		return nil, err
	}
	guard, err := newOriginGuard(allowLocal, st.AdminOrigin, st.DisplayOrigin)
	if err != nil {
		return nil, err
	}
	svc := &Service{store: store, guard: guard}
	svc.state.Store(st.State)
	if st.State == StateInitializing {
		if _, err := svc.claim.Issue(); err != nil {
			return nil, err
		}
	}
	return svc, nil
}

func (s *Service) State() string {
	if v, ok := s.state.Load().(string); ok && v != "" {
		return v
	}
	return StateInitializing
}

func (s *Service) Status(ctx context.Context) (Status, error) {
	return s.store.Load(ctx)
}

func (s *Service) ClaimCode() string {
	return s.claim.Code()
}

func (s *Service) VerifyClaim(raw string) bool {
	return s.claim.Verify(raw)
}

func (s *Service) CompleteInitialization(ctx context.Context, tx *sql.Tx, adminOrigin, displayOrigin string) error {
	return s.store.CompleteInitialization(ctx, tx, adminOrigin, displayOrigin)
}

func (s *Service) ApplyInitialized(adminOrigin, displayOrigin string) error {
	s.claim.Clear()
	s.state.Store(StateHealthy)
	return s.guard.Reload(adminOrigin, displayOrigin)
}

func (s *Service) OriginGuard(next http.Handler) http.Handler {
	return s.guard.Wrap(next)
}
