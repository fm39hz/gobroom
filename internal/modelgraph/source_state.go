package modelgraph

// SourceStateInput contains independent configured, observed and runtime facts.
type SourceStateInput struct {
	ConfiguredSourceEnabled bool
	ProviderEnabled         bool
	AccountEnabled          bool
	ActivationActive        bool
	Available               bool
	CatalogObservationKnown bool
	Listed                  bool
	RequestCompatibility    AssessmentState
	Health                  AssessmentState
	QuotaAdmission          AssessmentState
}

// AssessmentState distinguishes missing evidence from a positive or negative assessment.
type AssessmentState string

const (
	AssessmentUnknown AssessmentState = "unknown"
	AssessmentPass    AssessmentState = "pass"
	AssessmentFail    AssessmentState = "fail"
)

type CatalogObservation string

const (
	CatalogUnknown   CatalogObservation = "unknown"
	CatalogListed    CatalogObservation = "listed"
	CatalogNotListed CatalogObservation = "not_listed"
)

type EffectiveSourceState struct {
	ConfiguredSourceEnabled bool               `json:"configuredSourceEnabled"`
	ProviderEnabled         bool               `json:"providerEnabled"`
	AccountEnabled          bool               `json:"accountEnabled"`
	ActivationActive        bool               `json:"activationActive"`
	Available               bool               `json:"available"`
	Listed                  bool               `json:"listed"`
	CatalogObservation      CatalogObservation `json:"catalogObservation"`
	RequestCompatibility    AssessmentState    `json:"requestCompatibility"`
	Health                  AssessmentState    `json:"health"`
	QuotaAdmission          AssessmentState    `json:"quotaAdmission"`
	RequestCompatible       bool               `json:"requestCompatible"`
	Healthy                 bool               `json:"healthy"`
	QuotaAdmitted           bool               `json:"quotaAdmitted"`
	ConfiguredEligible      bool               `json:"configuredEligible"`
	RequestEligible         bool               `json:"requestEligible"`
	ConfiguredDisabled      bool               `json:"configuredDisabled"`
	ProviderDisabled        bool               `json:"providerDisabled"`
	AccountDisabled         bool               `json:"accountDisabled"`
	ActivationInactive      bool               `json:"activationInactive"`
	Unavailable             bool               `json:"unavailable"`
	Unlisted                bool               `json:"unlisted"`
	RequestIncompatible     bool               `json:"requestIncompatible"`
	Unhealthy               bool               `json:"unhealthy"`
	QuotaBlocked            bool               `json:"quotaBlocked"`
}

// EvaluateSourceState is pure: it derives eligibility without changing any input fact.
func EvaluateSourceState(in SourceStateInput) EffectiveSourceState {
	in.RequestCompatibility = normalizeAssessment(in.RequestCompatibility)
	in.Health = normalizeAssessment(in.Health)
	in.QuotaAdmission = normalizeAssessment(in.QuotaAdmission)
	configured := in.ConfiguredSourceEnabled && in.ProviderEnabled && in.AccountEnabled && in.ActivationActive && in.Available
	catalog := CatalogUnknown
	if in.CatalogObservationKnown {
		if in.Listed {
			catalog = CatalogListed
		} else {
			catalog = CatalogNotListed
		}
	}
	compatibilityPass := in.RequestCompatibility == AssessmentPass
	healthPass := in.Health == AssessmentPass
	quotaPass := in.QuotaAdmission == AssessmentPass
	// Configured eligibility records operator and availability state. Request
	// eligibility also requires positive catalog evidence when an observation
	// exists; an explicit not-listed result cannot be treated as requestable.
	requestEligible := configured && catalog != CatalogNotListed && compatibilityPass && healthPass && quotaPass
	return EffectiveSourceState{
		ConfiguredSourceEnabled: in.ConfiguredSourceEnabled, ProviderEnabled: in.ProviderEnabled,
		AccountEnabled: in.AccountEnabled, ActivationActive: in.ActivationActive,
		Available: in.Available, Listed: catalog == CatalogListed, CatalogObservation: catalog,
		RequestCompatibility: in.RequestCompatibility, Health: in.Health, QuotaAdmission: in.QuotaAdmission,
		RequestCompatible: compatibilityPass, Healthy: healthPass, QuotaAdmitted: quotaPass,
		ConfiguredEligible: configured,
		RequestEligible:    requestEligible,
		ConfiguredDisabled: !in.ConfiguredSourceEnabled, ProviderDisabled: !in.ProviderEnabled,
		AccountDisabled: !in.AccountEnabled, ActivationInactive: !in.ActivationActive,
		Unavailable: !in.Available, Unlisted: catalog == CatalogNotListed,
		RequestIncompatible: in.RequestCompatibility == AssessmentFail,
		Unhealthy:           in.Health == AssessmentFail,
		QuotaBlocked:        in.QuotaAdmission == AssessmentFail,
	}
}

func normalizeAssessment(value AssessmentState) AssessmentState {
	switch value {
	case AssessmentPass, AssessmentFail:
		return value
	default:
		return AssessmentUnknown
	}
}
