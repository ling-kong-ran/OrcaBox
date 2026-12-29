package bridge

import "testing"

func TestWindowsCLIPathPreservesUserEntries(t *testing.T) {
	const dir = `D:\工作台\resources\bin`
	t.Setenv("ORCABOX_TEST_HOME", `D:\工作台`)
	for _, tc := range []struct {
		before, after string
		expand        bool
	}{
		{"", dir, false},
		{`C:\A;C:\B`, `C:\A;C:\B;` + dir, false},
		{`C:\A;;%SystemRoot%;`, `C:\A;;%SystemRoot%;` + dir, true},
		{`"d:\工作台\RESOURCES\BIN\";C:\B`, `"d:\工作台\RESOURCES\BIN\";C:\B`, false},
		{`%ORCABOX_TEST_HOME%\resources\bin`, `%ORCABOX_TEST_HOME%\resources\bin`, true},
		{`%ORCABOX_TEST_HOME%\resources\bin`, `%ORCABOX_TEST_HOME%\resources\bin;` + dir, false},
	} {
		value, changed := appendWindowsPath(tc.before, dir, tc.expand)
		if value != tc.after || changed != (value != tc.before) {
			t.Fatalf("unexpected path after adding CLI to %q: %q", tc.before, value)
		}
		if again, modified := appendWindowsPath(value, dir, tc.expand); modified || again != value {
			t.Fatal("second invocation would rewrite the user PATH")
		}
	}
}
