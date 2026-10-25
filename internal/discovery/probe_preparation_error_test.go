package discovery

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestProbePreparationErrorKeepsCauseButHidesPrivateText(t *testing.T) {
	for _, cause := range []error{errors.New("private-native-error-marker"), fmt.Errorf("private-native-error-marker: %w", context.Canceled), fmt.Errorf("private-native-error-marker: %w", context.DeadlineExceeded)} {
		public := safeProbePreparationError(cause)
		if strings.Contains(public.Error(), "private-native-error-marker") {
			t.Fatal("private preparation cause reflected")
		}
		if !errors.Is(public, cause) {
			t.Fatal("preparation cause identity was lost")
		}
		for _, control := range []error{context.Canceled, context.DeadlineExceeded} {
			if errors.Is(public, control) != errors.Is(cause, control) {
				t.Fatal("cancellation/deadline identity changed")
			}
		}
	}
}
