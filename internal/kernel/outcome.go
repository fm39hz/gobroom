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

func (k *Kernel) reportFailure(route Route, outcome ClassifiedOutcome, err error, retryAfter time.Duration) {
	if k.observeOutcome(route, outcome) {
		return
	}
	if feedback, ok := k.Scheduler.gate.(FeedbackGate); ok {
		feedback.MarkFailureAfter(route, outcome.Class, err, retryAfter)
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
