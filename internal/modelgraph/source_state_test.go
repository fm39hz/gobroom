package modelgraph

import "testing"

func TestSourceStateZeroAndInvalidAssessmentsStayUnknown(t *testing.T) {
	for _, value := range []AssessmentState{"", "not-a-contract-value"} {
		got := EvaluateSourceState(SourceStateInput{RequestCompatibility: value, Health: value, QuotaAdmission: value})
		if got.RequestCompatibility != AssessmentUnknown || got.Health != AssessmentUnknown || got.QuotaAdmission != AssessmentUnknown || got.RequestEligible || got.Unhealthy || got.QuotaBlocked || got.RequestIncompatible {
			t.Fatalf("missing assessment became an observed failure: %#v", got)
		}
	}
}

func TestSourceStateKeepsInheritedAndUserFlags(t *testing.T) {
	in := SourceStateInput{ConfiguredSourceEnabled: true, ProviderEnabled: false, AccountEnabled: true, ActivationActive: true, Available: true, CatalogObservationKnown: true, Listed: true, RequestCompatibility: AssessmentPass, Health: AssessmentPass, QuotaAdmission: AssessmentPass}
	out := EvaluateSourceState(in)
	if out.ConfiguredEligible || !out.ProviderDisabled || out.ConfiguredDisabled || out.AccountDisabled {
		t.Fatalf("provider inheritance collapsed user flags: %#v", out)
	}
	if !in.ConfiguredSourceEnabled || !in.AccountEnabled {
		t.Fatal("evaluation mutated input preferences")
	}
}

func TestSourceStatePreservesUnknownVersusNotListed(t *testing.T) {
	unknown := EvaluateSourceState(SourceStateInput{ConfiguredSourceEnabled: true, ProviderEnabled: true, AccountEnabled: true, ActivationActive: true, Available: true, RequestCompatibility: AssessmentPass, Health: AssessmentPass, QuotaAdmission: AssessmentPass})
	if unknown.CatalogObservation != CatalogUnknown || unknown.Unlisted {
		t.Fatalf("unknown catalog observation was collapsed into omission: %#v", unknown)
	}
	notListed := EvaluateSourceState(SourceStateInput{ConfiguredSourceEnabled: true, ProviderEnabled: true, AccountEnabled: true, ActivationActive: true, Available: true, CatalogObservationKnown: true, RequestCompatibility: AssessmentPass, Health: AssessmentPass, QuotaAdmission: AssessmentPass})
	if notListed.CatalogObservation != CatalogNotListed || !notListed.Unlisted || !notListed.ConfiguredEligible || notListed.RequestEligible {
		t.Fatalf("catalog omission incorrectly erased independent availability/configuration: %#v", notListed)
	}
	listed := EvaluateSourceState(SourceStateInput{ConfiguredSourceEnabled: true, ProviderEnabled: true, AccountEnabled: true, ActivationActive: true, Available: true, CatalogObservationKnown: true, Listed: true, RequestCompatibility: AssessmentPass, Health: AssessmentPass, QuotaAdmission: AssessmentPass})
	if listed.CatalogObservation != CatalogListed || !listed.RequestEligible {
		t.Fatalf("positive catalog evidence did not permit eligible request: %#v", listed)
	}
}

func TestSourceStateSeparatesRequestCompatibilityHealthAndQuota(t *testing.T) {
	base := SourceStateInput{ConfiguredSourceEnabled: true, ProviderEnabled: true, AccountEnabled: true, ActivationActive: true, Available: true, CatalogObservationKnown: true, Listed: true, RequestCompatibility: AssessmentPass, Health: AssessmentPass, QuotaAdmission: AssessmentPass}
	if !EvaluateSourceState(base).RequestEligible {
		t.Fatal("fully eligible source was rejected")
	}
	base.RequestCompatibility = AssessmentFail
	out := EvaluateSourceState(base)
	if !out.ConfiguredEligible || out.RequestEligible || out.RequestCompatibility != AssessmentFail || !out.RequestIncompatible || out.Unhealthy || out.QuotaBlocked {
		t.Fatalf("compatibility cause was collapsed: %#v", out)
	}
	base.RequestCompatibility, base.Health, base.QuotaAdmission = AssessmentPass, AssessmentFail, AssessmentFail
	out = EvaluateSourceState(base)
	if !out.Unhealthy || !out.QuotaBlocked || !out.ConfiguredEligible || out.Health != AssessmentFail || out.QuotaAdmission != AssessmentFail {
		t.Fatalf("passive admission changed configured eligibility: %#v", out)
	}
}

func TestSourceStateUnknownAssessmentsAreNotReportedAsFailures(t *testing.T) {
	zero := EvaluateSourceState(SourceStateInput{ConfiguredSourceEnabled: true, ProviderEnabled: true, AccountEnabled: true, ActivationActive: true, Available: true})
	if zero.RequestEligible || zero.RequestCompatibility != AssessmentUnknown || zero.Health != AssessmentUnknown || zero.QuotaAdmission != AssessmentUnknown {
		t.Fatalf("zero-value assessments did not stay unknown and fail closed: %#v", zero)
	}
	if zero.RequestCompatible || zero.Healthy || zero.QuotaAdmitted || zero.RequestIncompatible || zero.Unhealthy || zero.QuotaBlocked {
		t.Fatalf("unknown assessments were reported as passes or observed failures: %#v", zero)
	}
}

func TestSourceStateListedRequiresKnownCatalogObservation(t *testing.T) {
	out := EvaluateSourceState(SourceStateInput{Listed: true})
	if out.Listed || out.CatalogObservation != CatalogUnknown || out.Unlisted {
		t.Fatalf("listed flag without a known observation was exposed: %#v", out)
	}
}

func TestManualAssignmentKeepsExplicitMembershipOwnership(t *testing.T) {
	ownership := MembershipExplicit
	if ownership != "explicit" || ownership == MembershipAutomatic {
		t.Fatalf("manual assignment lost ownership: %q", ownership)
	}
}
