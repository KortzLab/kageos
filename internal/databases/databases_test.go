package databases

import (
	"errors"
	"testing"
)

func TestCheckName(t *testing.T) {
	for _, ok := range []string{"shop", "_x", "Shop_2", "a123456789012345678901234567890123456789012345678901234567890ab"} {
		if err := CheckName("name", ok); err != nil {
			t.Errorf("CheckName(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "2shop", "shop-db", "shop db", "a`b", `a"b`, "a;b", "ab'c", "é", "a123456789012345678901234567890123456789012345678901234567890abc"} {
		var invalid *InvalidError
		if err := CheckName("name", bad); !errors.As(err, &invalid) {
			t.Errorf("CheckName(%q) = %v, want refused", bad, err)
		}
	}
	for _, system := range []string{"mysql", "postgres", "Root", "pg_monitor", "kageos_reader", "template1"} {
		if err := CheckName("name", system); !errors.Is(err, ErrSystem) {
			t.Errorf("CheckName(%q) = %v, want ErrSystem", system, err)
		}
	}
}

func TestCheckPassword(t *testing.T) {
	if err := CheckPassword(`a'b\c"d;e $f`); err != nil {
		t.Errorf("quotes and backslashes refused: %v", err)
	}
	for _, bad := range []string{"short", "twelve chars\n", string(make([]byte, 129))} {
		if CheckPassword(bad) == nil {
			t.Errorf("CheckPassword(%q) accepted", bad)
		}
	}
}

func TestQuoting(t *testing.T) {
	if got := sqlString(`it's a \' trap`); got != `'it''s a \\'' trap'` {
		t.Errorf("sqlString = %s", got)
	}
	if got := pgString(`it's a \' trap`); got != `'it''s a \'' trap'` {
		t.Errorf("pgString = %s", got)
	}
}
