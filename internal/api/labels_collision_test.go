package api

import "testing"

// Renaming a value to another value's default name folds the two into
// one tag on purpose and stays allowed; two renames to the same new
// name are refused.
func TestValidateLabelsMap_FoldAllowedDuplicateRefused(t *testing.T) {
	known := map[string]bool{"2160p": true, "1080p": true, "720p": true}
	cases := []struct {
		name   string
		labels map[string]string
		ok     bool
	}{
		{"new name", map[string]string{"2160p": "uhd"}, true},
		{"fold onto a default name", map[string]string{"1080p": "2160p"}, true},
		{"swap", map[string]string{"1080p": "2160p", "2160p": "1080p"}, true},
		{"two renames to one name", map[string]string{"720p": "hd", "1080p": "hd"}, false},
	}
	for _, c := range cases {
		err := validateLabelsMap("resolution", c.labels, known)
		if (err == nil) != c.ok {
			t.Errorf("%s: err=%v, want ok=%v", c.name, err, c.ok)
		}
	}
}
