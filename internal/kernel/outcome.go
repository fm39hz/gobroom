package kernel

import "time"

// observeOutcome reports rich evidence. It reports false when the gate only
// understands coarse success and failure.
func (k *Kernel) observeOutcome(route Route, outcome ClassifiedOutcome) bool {
	observer, ok := k.Scheduler.gate.(OutcomeObserver)
	if ok {
		observer.ObserveOutcome(route, outcome)
	}
	return ok
}

// reportFailure gives health the text the log gets. Health is persisted, so a
// provider's raw answer must not reach it.
func (a *attempt) reportFailure(outcome ClassifiedOutcome, err error, retryAfter time.Duration) {
	outcome.Message = safeFailureText(a.evidence.message, a.credential)
	if a.observeOutcome(a.route, outcome) {
		return
	}
	if feedback, ok := a.Scheduler.gate.(FeedbackGate); ok {
		feedback.MarkFailureAfter(a.route, outcome.Class, err, retryAfter)
	}
}

func (k *Kernel) reportSuccess(route Route) {
	if k.observeOutcome(route, ClassifiedOutcome{Class: ErrorTerminal, Cause: CauseSuccess, Effect: EffectAccepted, Scope: ScopeOperation, Retry: RetryNow, Confidence: 1, Evidence: []EvidenceSource{EvidenceSuccessBody}}) {
		return
	}
	if feedback, ok := k.Scheduler.gate.(FeedbackGate); ok {
		feedback.MarkSuccess(route)
	}
}

// inferredOutcome is the kernel's own evidence, when no provider classified it.
func inferredOutcome(class ErrorClass, cause OutcomeCause, effect UpstreamEffect, confidence float64, err error) ClassifiedOutcome {
	return ClassifiedOutcome{Class: class, Cause: cause, Effect: effect, Scope: ScopeOperation, Retry: RetryAfter, Confidence: confidence, Evidence: []EvidenceSource{EvidenceInferred}, Message: err.Error()}
}
