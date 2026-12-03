package pod

import (
	"strings"
)

const (
	KueueFlavorLabelPrefix string = "kueue.konflux-ci.dev/requests-"
)

// HasFlavor reports whether any annotation key uses the flavor prefix, even with an empty suffix.
func HasFlavor(annotations map[string]string) bool {
	for l := range annotations {
		if strings.HasPrefix(l, KueueFlavorLabelPrefix) {
			return true
		}
	}
	return false
}

// ExtractFlavor returns the flavor suffix of the first matching annotation key.
// A key equal to the prefix alone has no flavor and is ignored.
func ExtractFlavor(annotations map[string]string) (string, bool) {
	for l := range annotations {
		if flavor, found := strings.CutPrefix(l, KueueFlavorLabelPrefix); found && flavor != "" {
			return flavor, true
		}
	}
	return "", false
}
