package bridge

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf16"
)

// Some tools store one versioned connection per model, with a separate
// reference to the active connection. The fields to maintain and copy to
// the reference come only from an embedded recipe.
type recordLayout struct {
	Key, ID, Revision, Created, Updated string
	Reference                           []string
}

func newRecordID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0xf | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func validRecordID(id string) bool {
	if len(id) != 36 || id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' {
		return false
	}
	for i, c := range id {
		if i != 8 && i != 13 && i != 18 && i != 23 && !strings.ContainsRune("0123456789abcdefABCDEF", c) {
			return false
		}
	}
	return true
}

func textUnits(s string) int {
	n := 0
	for _, c := range s {
		n += utf16.RuneLen(c)
	}
	return n
}

// Preserve IDs and creation times across reorderings. Advance a revision
// only when the underlying connection changes, not just its selection.
// Readers check both ID and revision before sending a request.
func (layout recordLayout) bind(v nativeValues, current, desired any) error {
	old, _ := current.([]any)
	rows, ok := desired.([]any)
	if !ok || v.reference == nil {
		return errNativeConfig
	}
	byKey := map[string]map[string]any{}
	seen := map[string]bool{}
	for _, item := range old {
		m, _ := item.(map[string]any)
		id, _ := m[layout.ID].(string)
		k, _ := m[layout.Key].(string)
		if !validRecordID(id) || seen[id] || k == "" || byKey[k] != nil {
			return errNativeConfig
		}
		byKey[k], seen[id] = m, true
	}
	for _, item := range rows {
		m, _ := item.(map[string]any)
		k, _ := m[layout.Key].(string)
		if k == "" {
			return errNativeConfig
		}
		prior := byKey[k]
		if prior == nil {
			m[layout.ID], m[layout.Revision] = newRecordID(), 1
			m[layout.Created], m[layout.Updated] = v.now, v.now
		} else {
			for _, field := range []string{layout.ID, layout.Revision, layout.Created, layout.Updated} {
				m[field] = prior[field]
			}
			for _, field := range []string{layout.Created, layout.Updated} {
				stamp, _ := m[field].(string)
				if _, err := time.Parse(time.RFC3339Nano, stamp); err != nil {
					return errNativeConfig
				}
			}
			number, _ := prior[layout.Revision].(json.Number)
			revision, err := number.Int64()
			if err != nil || revision < 1 || revision >= 1<<53-1 {
				return errNativeConfig
			}
			if providerHash(m) != providerHash(prior) {
				m[layout.Revision], m[layout.Updated] = revision+1, v.now
			}
		}
		if k == v.model {
			for _, name := range layout.Reference {
				if m[name] == nil {
					return errNativeConfig
				}
				v.reference[name] = m[name]
			}
		}
	}
	return nil
}
