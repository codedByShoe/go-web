package inertia

import (
	"net/http"
	"strings"
)

const (
	// HeaderInertia identifies Inertia XHR requests and responses.
	HeaderInertia = "X-Inertia"
	// HeaderVersion carries the client's current asset version hash.
	HeaderVersion = "X-Inertia-Version"
	// HeaderLocation instructs the Inertia client to perform a hard visit to a URL.
	HeaderLocation = "X-Inertia-Location"
	// HeaderPartialComponent names the target component for a partial reload.
	HeaderPartialComponent = "X-Inertia-Partial-Component"
	// HeaderPartialData lists the comma-separated prop keys to include in a partial reload.
	HeaderPartialData = "X-Inertia-Partial-Data"
	// HeaderPartialExcept lists the comma-separated prop keys to exclude in a partial reload.
	HeaderPartialExcept = "X-Inertia-Partial-Except"
	// HeaderReset lists the comma-separated merge prop keys to reset on the client.
	HeaderReset = "X-Inertia-Reset"
	// HeaderErrorBag specifies the named error bag for validation errors.
	HeaderErrorBag = "X-Inertia-Error-Bag"
	// HeaderExceptOnceProps lists once-prop keys already cached on the client.
	HeaderExceptOnceProps = "X-Inertia-Except-Once-Props"
	// HeaderInfiniteScrollMergeIntent indicates whether infinite scroll items should append or prepend.
	HeaderInfiniteScrollMergeIntent = "X-Inertia-Infinite-Scroll-Merge-Intent"
)

// IsInertiaRequest reports whether r is an Inertia XHR request.
func IsInertiaRequest(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get(HeaderInertia), "true")
}

// IsPartialRequest reports whether r is a partial Inertia reload targeting component.
func IsPartialRequest(r *http.Request, component string) bool {
	return IsInertiaRequest(r) && r.Header.Get(HeaderPartialComponent) == component
}

func parseHeaderSet(r *http.Request, header string) map[string]bool {
	raw := r.Header.Get(header)
	if raw == "" {
		return nil
	}

	set := make(map[string]bool)
	for part := range strings.SplitSeq(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			set[trimmed] = true
		}
	}
	if len(set) == 0 {
		return nil
	}
	return set
}
