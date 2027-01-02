package daemon

import "github.com/fm39hz/gobroom/internal/control"

// The protocol is owned by the control package; these names are kept for the
// embedding API in pkg/daemon.
type (
	IPCRequest                   = control.Request
	IPCResponse                  = control.Response
	AuthorizationSetupView       = control.AuthorizationSetupView
	AuthorizationSetupStartMode  = control.AuthorizationSetupStartMode
	AuthorizationSetupStartInput = control.AuthorizationSetupStartInput
	AuthorizationCallbackView    = control.AuthorizationCallbackView
	AuthorizationCallbackMode    = control.AuthorizationCallbackMode
	CredentialActivationView     = control.CredentialActivationView
	CredentialActivationProgress = control.CredentialActivationProgress
	CredentialTransition         = control.CredentialTransition
	UsageDetailOptions           = control.UsageDetailOptions
	UsageDetailRequest           = control.UsageDetailRequest
	LogRecord                    = control.LogRecord
	OperationProbeRequest        = control.OperationProbeInput
	ProbeFileSpec                = control.ProbeFileSpec
)

const (
	AuthorizationSetupNew             = control.AuthorizationSetupNew
	AuthorizationSetupResume          = control.AuthorizationSetupResume
	AuthorizationCallbackLoopback     = control.AuthorizationCallbackLoopback
	AuthorizationCallbackManual       = control.AuthorizationCallbackManual
	AuthorizationCallbackProxiedHTTPS = control.AuthorizationCallbackProxiedHTTPS
	CredentialRenewal                 = control.CredentialRenewal
	PrincipalReplacement              = control.PrincipalReplacement
)

var (
	CallIPC            = control.Do
	CallOperationProbe = control.CallOperationProbe
)
