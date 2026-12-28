package fork

import "testing"

func TestDecodeFlagsAndLabels(t *testing.T) {
	var fi FinderInfo
	fi.SetFlags(FlagHasBundle | FlagHasCustomIcon | FlagIsInvisible | FlagIsStationery | FlagHasBeenInited)
	fi.SetLabel(6) // Red / Hot

	d := fi.DecodedFlags()
	if d.Label != 6 || d.LabelName != "Red" {
		t.Fatalf("got label %d (%q), want 6 (Red)", d.Label, d.LabelName)
	}
	if !d.HasBundle || !d.HasCustomIcon || !d.Invisible || !d.Stationery || !d.Inited {
		t.Fatalf("expected all 5 flags set, got %+v", d)
	}

	fi.SetFlag(FlagHasBeenInited, false)
	fi.SetFlag(FlagIsInvisible, false)
	fi.SetLabel(0)
	d = fi.DecodedFlags()
	if d.Label != 0 || d.LabelName != "None" {
		t.Fatalf("got label %d (%q), want 0 (None)", d.Label, d.LabelName)
	}
	if d.Inited || d.Invisible {
		t.Fatalf("expected Inited and Invisible cleared, got %+v", d)
	}
	if !d.HasBundle || !d.HasCustomIcon || !d.Stationery {
		t.Fatalf("expected remaining flags preserved, got %+v", d)
	}
}

func TestParseLabel(t *testing.T) {
	cases := map[string]int{
		"0": 0, "none": 0,
		"1": 1, "gray": 1, "Project2": 1,
		"2": 2, "green": 2, "Project 1": 2,
		"3": 3, "purple": 3, "Personal": 3,
		"4": 4, "blue": 4, "Cool": 4,
		"5": 5, "yellow": 5, "In Progress": 5,
		"6": 6, "red": 6, "Hot": 6,
		"7": 7, "orange": 7, "Essential": 7,
	}
	for in, want := range cases {
		got, err := ParseLabel(in)
		if err != nil || got != want {
			t.Errorf("ParseLabel(%q) = (%d, %v), want (%d, nil)", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "8", "-1", "magenta"} {
		if _, err := ParseLabel(bad); err == nil {
			t.Errorf("ParseLabel(%q) expected error", bad)
		}
	}
}
