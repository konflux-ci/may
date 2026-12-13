package pod

import (
	"strings"
)

const (
	KueueFlavorLabelPrefix string = "kueue.konflux-ci.dev/requests-"
)

// ExtractFlavor returns the flavor suffix of one annotation key that uses the
// flavor prefix. A key equal to the prefix alone has no flavor and is skipped.
// If several keys match, the selected key is undefined.
func ExtractFlavor(annotations map[string]string) (string, bool) {
	for l := range annotations {
		if flavor, found := strings.CutPrefix(l, KueueFlavorLabelPrefix); found && flavor != "" {
			return flavor, true
		}
	}
	return "", false
}
