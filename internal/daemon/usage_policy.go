package daemon

import (
	"context"
	"crypto/subtle"
	"fmt"
	"net/http"
	"time"

	"github.com/fm39hz/gobroom/internal/api"
	"github.com/fm39hz/gobroom/internal/control"
	"github.com/fm39hz/gobroom/internal/kernel"
	"github.com/fm39hz/gobroom/internal/store"
)

// UsagePolicy is a host-side grant, separate from module classification and
// caller authorization. Capturing data never grants permission to read it.
type UsagePolicy struct {
	MaxValues              int
	MaxExtensionBytes      int64
	CaptureRaw             bool
	MaxRawBytes            int64
	Retention              time.Duration
	AllowManagementDetails bool
	AllowPrivateDetails    bool
	AllowRawDetails        bool
}

func DefaultUsagePolicy() UsagePolicy {
	limits := kernel.DefaultUsageLimits()
	return UsagePolicy{MaxValues: limits.MaxValues, MaxExtensionBytes: limits.MaxExtensionBytes, MaxRawBytes: kernel.DefaultUsageCapturePolicy().MaxBytes, Retention: 30 * 24 * time.Hour}
}

// Control authentication is independent of inference access. This wrapper
// protects every HTTP management route; Unix IPC retains socket ownership.
func (d *Daemon) controlHTTPHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/network/control", d.networkHTTPControl)
	mux.HandleFunc("POST /api/usage/detail", func(w http.ResponseWriter, r *http.Request) {
		var params map[string]any
		if err := control.DecodeHTTPBody(w, r, 4096, &params); err != nil {
			control.WriteHTTPError(w, err)
			return
		}
		d.serveHTTPControl(w, r, control.UsageDetail.Name(), params, http.StatusOK, "")
	})
	d.registerHTTPResources(mux)
	mux.Handle("/", d.server.HandlerWithOptions(api.HandlerOptions{ControlPlane: true}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		want := "Bearer " + d.config.HTTPControlToken
		if d.config.HTTPControlToken == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(want)) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			control.WriteHTTPResult(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized", "code": string(control.CodeDenied)})
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// Retention is also a disclosure boundary. Cleanup may legitimately lag under
// load; read only common metadata first and deny expired payloads even then.
// Callers must authorize the requested classes before entering this method.
func (d *Daemon) fetchUsageDetail(ctx context.Context, id int64, options UsageDetailOptions) (store.UsageDetailRecord, error) {
	metadata, err := d.store.UsageDetail(ctx, id, UsageDetailOptions{})
	if err != nil {
		return store.UsageDetailRecord{}, err
	}
	at, err := time.Parse(time.RFC3339Nano, metadata.Event.Timestamp)
	if err != nil || at.Before(time.Now().Add(-d.usagePolicy.Retention)) {
		return store.UsageDetailRecord{}, fmt.Errorf("usage detail expired or unavailable")
	}
	if !options.IncludeExtensions && !options.IncludeRaw {
		return metadata, nil
	}
	return d.store.UsageDetail(ctx, id, options)
}

func (policy UsagePolicy) Validate() error {
	if policy.MaxValues <= 0 || policy.MaxExtensionBytes <= 0 || policy.MaxRawBytes <= 0 || policy.Retention <= 0 {
		return fmt.Errorf("usage bounds and retention must be positive")
	}
	if (policy.AllowPrivateDetails || policy.AllowRawDetails) && !policy.AllowManagementDetails {
		return fmt.Errorf("private/raw usage grants require management details")
	}
	return nil
}

func (policy UsagePolicy) Authorize(options UsageDetailOptions) error {
	if !policy.AllowManagementDetails {
		return control.Fail(control.CodeDenied, "usage details are disabled by host policy")
	}
	if options.IncludePrivate && !options.IncludeExtensions {
		return control.Fail(control.CodeInvalidParams, "private usage requires extension details")
	}
	if options.IncludePrivate && !policy.AllowPrivateDetails {
		return control.Fail(control.CodeDenied, "private usage details are disabled by host policy")
	}
	if options.IncludeRaw && !policy.AllowRawDetails {
		return control.Fail(control.CodeDenied, "raw usage details are disabled by host policy")
	}
	return nil
}
