package bridge

import (
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// Check the access list itself. os.FileMode on Windows only exposes
// read-only vs writable and cannot detect a lost custom or inherited ACE.
func TestChatSettingsKeepWindowsPermissions(t *testing.T) {
	for _, policy := range []string{"inherited", "private", "custom"} {
		t.Run(policy, func(t *testing.T) {
			home, config := chatSandbox(t)
			name := filepath.Join(home, ".orca", "settings.json")
			writeChatFixture(t, name, `{"agents.openAs":"terminal"}`)
			switch policy {
			case "private":
				must(t, restrictKey(name))
			case "custom":
				user, err := windows.GetCurrentProcessToken().GetTokenUser()
				must(t, err)
				sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")(A;;FR;;;SY)")
				must(t, err)
				acl, _, err := sd.DACL()
				must(t, err)
				must(t, windows.SetNamedSecurityInfo(name, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil))
			}
			before, err := chatACL(name)
			must(t, err)
			must(t, configureChatDefaultAt(home, config))
			if readChatFixture(t, name) != `{"agents.openAs":"chat"}` {
				t.Fatal("did not replace the expected settings")
			}
			after, err := chatACL(name)
			must(t, err)
			if before.String() != after.String() {
				t.Fatal("settings permissions or inheritance changed")
			}
		})
	}
}
