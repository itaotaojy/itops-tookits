package ui

import (
	"testing"

	"it-ops-tookits/internal/tool"
)

func TestFieldVisible(t *testing.T) {
	var a *App // fieldVisible 不依赖 App 实例状态
	fs := &formState{
		text: map[string]string{"format": "rfc5424", "stop": "count"},
		flag: map[string]bool{"bom": true},
	}

	cases := []struct {
		name string
		vis  map[string][]string
		want bool
	}{
		{"无联动始终显示", nil, true},
		{"命中允许值", map[string][]string{"format": {"rfc3164", "rfc5424"}}, true},
		{"未命中隐藏", map[string][]string{"format": {"raw"}}, false},
		{"多依赖 AND 全中", map[string][]string{"format": {"rfc5424"}, "stop": {"count"}}, true},
		{"多依赖其一不中", map[string][]string{"format": {"rfc5424"}, "stop": {"duration"}}, false},
		{"布尔依赖为真", map[string][]string{"bom": {"true"}}, true},
		{"布尔依赖为假", map[string][]string{"bom": {"false"}}, false},
		{"未知依赖按 false", map[string][]string{"missing": {"true"}}, false},
	}

	for _, tc := range cases {
		fld := tool.Field{Key: "x", Visible: tc.vis}
		if got := a.fieldVisible(fs, fld); got != tc.want {
			t.Errorf("%s: fieldVisible=%v want %v", tc.name, got, tc.want)
		}
	}
}
