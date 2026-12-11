package service

import "sync/atomic"

// OAuth2Metrics is a process-level snapshot of the OAuth2 login flow counters.
//
// The counters are exported through the admin metrics API
// (GET /api/v1/metrics/overview, field "auth_oauth2"). They are plain atomic
// counters, not histograms: enough to tell "is the SSO loop breaker firing?"
// from a dashboard or a scraping job without parsing logs.
type OAuth2Metrics struct {
	AuthorizeRedirectTotal  uint64 `json:"oauth2_authorize_redirect_total"`
	CallbackOKTotal         uint64 `json:"oauth2_callback_ok_total"`
	CallbackStateMissTotal  uint64 `json:"oauth2_callback_state_miss_total"`
	ExchangeFailureTotal    uint64 `json:"oauth2_exchange_failure_total"`
	LoopBreakerTotal        uint64 `json:"oauth2_loop_breaker_total"`
	LoopRecoveredTotal      uint64 `json:"oauth2_loop_recovered_total"`
	CallbackIncompleteTotal uint64 `json:"oauth2_callback_incomplete_total"`
	LoginRestartTotal       uint64 `json:"oauth2_login_restart_total"`
	SessionTrimmedTotal     uint64 `json:"oauth2_session_trimmed_total"`
}

var oauth2Metrics struct {
	authorizeRedirectTotal  atomic.Uint64
	callbackOKTotal         atomic.Uint64
	callbackStateMissTotal  atomic.Uint64
	exchangeFailureTotal    atomic.Uint64
	loopBreakerTotal        atomic.Uint64
	loopRecoveredTotal      atomic.Uint64
	callbackIncompleteTotal atomic.Uint64
	loginRestartTotal       atomic.Uint64
	sessionTrimmedTotal     atomic.Uint64
}

// GetOAuth2Metrics returns the current counter snapshot.
func GetOAuth2Metrics() OAuth2Metrics {
	return OAuth2Metrics{
		AuthorizeRedirectTotal:  oauth2Metrics.authorizeRedirectTotal.Load(),
		CallbackOKTotal:         oauth2Metrics.callbackOKTotal.Load(),
		CallbackStateMissTotal:  oauth2Metrics.callbackStateMissTotal.Load(),
		ExchangeFailureTotal:    oauth2Metrics.exchangeFailureTotal.Load(),
		LoopBreakerTotal:        oauth2Metrics.loopBreakerTotal.Load(),
		LoopRecoveredTotal:      oauth2Metrics.loopRecoveredTotal.Load(),
		CallbackIncompleteTotal: oauth2Metrics.callbackIncompleteTotal.Load(),
		LoginRestartTotal:       oauth2Metrics.loginRestartTotal.Load(),
		SessionTrimmedTotal:     oauth2Metrics.sessionTrimmedTotal.Load(),
	}
}

func recordOAuth2AuthorizeRedirect()  { oauth2Metrics.authorizeRedirectTotal.Add(1) }
func recordOAuth2CallbackOK()         { oauth2Metrics.callbackOKTotal.Add(1) }
func recordOAuth2CallbackStateMiss()  { oauth2Metrics.callbackStateMissTotal.Add(1) }
func recordOAuth2ExchangeFailure()    { oauth2Metrics.exchangeFailureTotal.Add(1) }
func recordOAuth2LoopBreaker()        { oauth2Metrics.loopBreakerTotal.Add(1) }
func recordOAuth2LoopRecovered()      { oauth2Metrics.loopRecoveredTotal.Add(1) }
func recordOAuth2CallbackIncomplete() { oauth2Metrics.callbackIncompleteTotal.Add(1) }
func recordOAuth2LoginRestart()       { oauth2Metrics.loginRestartTotal.Add(1) }
func recordOAuth2SessionTrimmed()     { oauth2Metrics.sessionTrimmedTotal.Add(1) }
