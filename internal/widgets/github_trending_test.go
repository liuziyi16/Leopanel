package widgets

import (
	"context"
	"testing"
)

func TestGithubTrendingWidget(t *testing.T) {
	if !ValidSize("4x2") {
		t.Fatal("4x2 should be a valid wide size")
	}
	w, ok := DefaultRegistry().Get("github-trending")
	if !ok {
		t.Fatal("github-trending not registered")
	}
	var gotPeriod, gotLang string
	deps := &Deps{GithubTrending: func(ctx context.Context, period, language string) (any, error) {
		gotPeriod, gotLang = period, language
		return map[string]any{"items": []any{}}, nil
	}}
	params, err := ValidateParams(w, map[string]any{"period": "week", "language": "Go"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Fetch(context.Background(), deps, params); err != nil {
		t.Fatal(err)
	}
	if gotPeriod != "week" || gotLang != "Go" {
		t.Fatalf("period/lang = %q/%q", gotPeriod, gotLang)
	}
	// 非法周期回落 month；无数据源不报错
	params, _ = ValidateParams(w, map[string]any{"period": "year"})
	w.Fetch(context.Background(), deps, params)
	if gotPeriod != "month" {
		t.Fatalf("bad period fallback = %q", gotPeriod)
	}
	if _, err := w.Fetch(context.Background(), &Deps{}, params); err != nil {
		t.Fatal(err)
	}
}
