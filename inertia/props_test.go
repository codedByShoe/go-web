package inertia

import (
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"testing/fstest"
	"time"
)

func newPropsTestInertia() *Inertia {
	return New("", "app.gohtml", "v1", fstest.MapFS{
		"app.gohtml": &fstest.MapFile{Data: []byte(`{{ marshal .page }}`)},
	})
}

func TestPropsPrecedenceAndLazyEvaluation(t *testing.T) {
	im := newPropsTestInertia()
	im.ShareProp("shared", "global")
	im.ShareProp("override", "from-shared")
	im.ShareProp("inlineOverride", "from-shared")

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	ctx := req.Context()
	ctx = im.WithProp(ctx, "override", "from-ctx")
	ctx = im.WithProp(ctx, "inlineOverride", "from-ctx")
	ctx = im.WithProp(ctx, "fnSimple", func() any { return "lazy-1" })
	ctx = im.WithProp(ctx, "fnErr", func() (any, error) { return "lazy-2", nil })
	ctx = im.WithProp(ctx, "fnCtx", func(c context.Context) any { return "lazy-3" })
	ctx = im.WithProp(ctx, "fnCtxErr", func(c context.Context) (any, error) { return "lazy-4", nil })
	req = req.WithContext(ctx)

	page, err := im.buildPage(req, "Home", Props{
		"inlineOverride": "from-inline",
	})
	if err != nil {
		t.Fatalf("unexpected buildPage error: %v", err)
	}

	if page.Props["shared"] != "global" ||
		page.Props["override"] != "from-ctx" ||
		page.Props["inlineOverride"] != "from-inline" ||
		page.Props["fnSimple"] != "lazy-1" ||
		page.Props["fnErr"] != "lazy-2" ||
		page.Props["fnCtx"] != "lazy-3" ||
		page.Props["fnCtxErr"] != "lazy-4" {
		t.Fatalf("unexpected evaluated props: %+v", page.Props)
	}
}

func TestOptionalAlwaysAndPartialReloads(t *testing.T) {
	im := newPropsTestInertia()

	optionalCalls := 0
	alwaysCalls := 0

	makeReq := func(partial bool, only, except string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, "/users", nil)
		ctx := req.Context()
		ctx = im.WithOptionalProp(ctx, "optCtx", func() any {
			optionalCalls++
			return "opt-val"
		})
		ctx = im.WithAlwaysProp(ctx, "auth", func() any {
			alwaysCalls++
			return "user-1"
		})
		req = req.WithContext(ctx)
		if partial {
			req.Header.Set(HeaderInertia, "true")
			req.Header.Set(HeaderPartialComponent, "Users")
			if only != "" {
				req.Header.Set(HeaderPartialData, only)
			}
			if except != "" {
				req.Header.Set(HeaderPartialExcept, except)
			}
		}
		return req
	}

	// Initial visit: optional skipped, always included, regular included.
	page1, err := im.buildPage(makeReq(false, "", ""), "Users", Props{
		"users":   []string{"a", "b"},
		"optInline": Optional(func() any { optionalCalls++; return "opt2" }),
		"alwaysInline": Always("always2"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if optionalCalls != 0 || alwaysCalls != 1 {
		t.Fatalf("unexpected call counts on initial: opt=%d always=%d", optionalCalls, alwaysCalls)
	}
	if _, ok := page1.Props["optCtx"]; ok {
		t.Fatal("did not expect optCtx on initial load")
	}
	if page1.Props["auth"] != "user-1" || page1.Props["alwaysInline"] != "always2" || page1.Props["users"] == nil {
		t.Fatalf("unexpected props on initial load: %+v", page1.Props)
	}

	// Partial reload requesting optCtx and excluding users.
	page2, err := im.buildPage(makeReq(true, "optCtx, optInline", "optInline"), "Users", Props{
		"users":     []string{"a"},
		"optInline": Optional("opt2"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if optionalCalls != 1 || alwaysCalls != 2 {
		t.Fatalf("unexpected call counts on partial: opt=%d always=%d", optionalCalls, alwaysCalls)
	}
	if page2.Props["optCtx"] != "opt-val" || page2.Props["auth"] != "user-1" {
		t.Fatalf("unexpected props on partial load: %+v", page2.Props)
	}
	if _, ok := page2.Props["optInline"]; ok {
		t.Fatal("expected optInline excluded by X-Inertia-Partial-Except")
	}
	if _, ok := page2.Props["users"]; ok {
		t.Fatal("expected users excluded because not in X-Inertia-Partial-Data")
	}

	// Partial reload with X-Inertia-Partial-Except only (no Partial-Data).
	reqExceptOnly := makeReq(true, "", "users")
	page3, err := im.buildPage(reqExceptOnly, "Users", Props{"users": "x", "keep": "y"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := page3.Props["users"]; ok {
		t.Fatal("expected users excluded by Partial-Except")
	}
	if page3.Props["keep"] != "y" || page3.Props["auth"] != "user-1" {
		t.Fatalf("unexpected props with Partial-Except: %+v", page3.Props)
	}

	// Partial reload targeting a DIFFERENT component behaves as full reload.
	reqMismatch := httptest.NewRequest(http.MethodGet, "/users", nil)
	reqMismatch.Header.Set(HeaderInertia, "true")
	reqMismatch.Header.Set(HeaderPartialComponent, "OtherComponent")
	reqMismatch.Header.Set(HeaderPartialData, "optInline")
	page4, err := im.buildPage(reqMismatch, "Users", Props{
		"users":     "all",
		"optInline": Optional("nope"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := page4.Props["optInline"]; ok {
		t.Fatal("mismatched partial component should not trigger optional prop")
	}
	if page4.Props["users"] != "all" {
		t.Fatalf("expected full props on component mismatch: %+v", page4.Props)
	}
}

func TestDeferredAndRescuedDeferredProps(t *testing.T) {
	im := newPropsTestInertia()
	evalCount := 0

	// Initial load: deferred props omitted from props, listed under deferredProps.
	req1 := httptest.NewRequest(http.MethodGet, "/feed", nil)
	ctx := req1.Context()
	ctx = im.WithDeferredProp(ctx, "stats", func() any { evalCount++; return 42 })
	ctx = im.WithRescuedDeferredProp(ctx, "recs", func() (any, error) {
		return nil, errors.New("recs timeout")
	}, "sidebar")
	req1 = req1.WithContext(ctx)

	page1, err := im.buildPage(req1, "Feed", Props{
		"inlineDef": Defer("ok", "sidebar"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if evalCount != 0 {
		t.Fatal("deferred prop must not be evaluated on initial visit")
	}
	if len(page1.Props) != 0 {
		t.Fatalf("expected no props on initial visit, got %+v", page1.Props)
	}
	if !slices.Equal(page1.DeferredProps["default"], []string{"stats"}) ||
		!slices.Equal(page1.DeferredProps["sidebar"], []string{"inlineDef", "recs"}) {
		t.Fatalf("unexpected deferredProps: %+v", page1.DeferredProps)
	}

	// Partial reload: stats succeeds, recs fails and is rescued.
	req2 := httptest.NewRequest(http.MethodGet, "/feed", nil)
	req2 = req2.WithContext(ctx)
	req2.Header.Set(HeaderInertia, "true")
	req2.Header.Set(HeaderPartialComponent, "Feed")
	req2.Header.Set(HeaderPartialData, "stats,recs")

	page2, err := im.buildPage(req2, "Feed", nil)
	if err != nil {
		t.Fatal(err)
	}
	if page2.Props["stats"] != 42 {
		t.Fatalf("expected stats=42, got %+v", page2.Props)
	}
	if _, ok := page2.Props["recs"]; ok {
		t.Fatal("rescued deferred prop should be omitted from props")
	}
	if !slices.Equal(page2.RescuedProps, []string{"recs"}) {
		t.Fatalf("expected rescuedProps=[recs], got %v", page2.RescuedProps)
	}

	// Unrescued deferred prop error propagates.
	req3 := httptest.NewRequest(http.MethodGet, "/feed", nil)
	req3.Header.Set(HeaderInertia, "true")
	req3.Header.Set(HeaderPartialComponent, "Feed")
	req3.Header.Set(HeaderPartialData, "bad")
	boom := errors.New("boom")
	_, err = im.buildPage(req3, "Feed", Props{
		"bad": Defer(func() (any, error) { return nil, boom }),
	})
	if !errors.Is(err, boom) {
		t.Fatalf("expected unrescued error, got %v", err)
	}

	// RescuedDefer inline constructor & not-requested partial returns empty.
	req4 := httptest.NewRequest(http.MethodGet, "/feed", nil)
	req4.Header.Set(HeaderInertia, "true")
	req4.Header.Set(HeaderPartialComponent, "Feed")
	req4.Header.Set(HeaderPartialData, "other")
	page4, err := im.buildPage(req4, "Feed", Props{
		"r": RescuedDefer("ok"),
	})
	if err != nil || len(page4.Props) != 0 {
		t.Fatalf("unexpected partial skip result: %+v err=%v", page4, err)
	}
}

func TestMergeScrollAndResetProps(t *testing.T) {
	im := newPropsTestInertia()

	req := httptest.NewRequest(http.MethodGet, "/posts", nil)
	ctx := req.Context()
	ctx = im.WithMergeProp(ctx, "posts", []int{1, 2}, nil, MatchOn("id", ""))
	ctx = im.WithDeepMergeProp(ctx, "tree", map[string]any{"a": 1}, MatchOn("key"))
	ctx = im.WithPrependProp(ctx, "notices", []string{"hi"})
	ctx = im.WithProp(ctx, "ctxFeed", []string{"x"})
	ctx = im.WithScrollProp(ctx, "ctxFeed", ScrollMetadata{
		PageName:     "feedPage",
		PreviousPage: nil,
		NextPage:     2,
		CurrentPage:  1,
	})
	req = req.WithContext(ctx)

	page, err := im.buildPage(req, "Posts", Props{
		"inlineMerge":   Merge([]int{3}),
		"inlineDeep":    DeepMerge(map[string]int{"b": 2}),
		"inlinePrepend": Prepend([]string{"yo"}),
		"inlineScroll": Scroll([]string{"s1"}, ScrollMetadata{
			PageName:     "page",
			PreviousPage: 1,
			NextPage:     3,
			CurrentPage:  2,
		}, nil, MatchOn("id")),
	})
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(page.MergeProps, []string{"ctxFeed", "inlineMerge", "inlineScroll", "posts"}) {
		t.Fatalf("unexpected MergeProps: %v", page.MergeProps)
	}
	if !slices.Equal(page.DeepMergeProps, []string{"inlineDeep", "tree"}) {
		t.Fatalf("unexpected DeepMergeProps: %v", page.DeepMergeProps)
	}
	if !slices.Equal(page.PrependProps, []string{"inlinePrepend", "notices"}) {
		t.Fatalf("unexpected PrependProps: %v", page.PrependProps)
	}
	if !slices.Equal(page.MatchPropsOn, []string{"inlineScroll.id", "posts.id", "tree.key"}) {
		t.Fatalf("unexpected MatchPropsOn: %v", page.MatchPropsOn)
	}
	if len(page.ScrollProps) != 2 || page.ScrollProps["ctxFeed"].PageName != "feedPage" {
		t.Fatalf("unexpected ScrollProps: %+v", page.ScrollProps)
	}

	// Test X-Inertia-Infinite-Scroll-Merge-Intent=prepend & append, plus X-Inertia-Reset.
	reqPrepend := httptest.NewRequest(http.MethodGet, "/posts", nil)
	reqPrepend.Header.Set(HeaderInfiniteScrollMergeIntent, "prepend")
	reqPrepend.Header.Set(HeaderReset, "inlineMerge")
	pagePrepend, err := im.buildPage(reqPrepend, "Posts", Props{
		"inlineMerge":  Merge([]int{1}),
		"inlineScroll": Scroll([]string{"s0"}, ScrollMetadata{PageName: "p", CurrentPage: 1}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(pagePrepend.MergeProps) != 0 {
		t.Fatalf("expected inlineMerge reset and inlineScroll prepended, got MergeProps=%v", pagePrepend.MergeProps)
	}
	if !slices.Equal(pagePrepend.PrependProps, []string{"inlineScroll"}) {
		t.Fatalf("expected inlineScroll in PrependProps, got %v", pagePrepend.PrependProps)
	}

	reqAppend := httptest.NewRequest(http.MethodGet, "/posts", nil)
	reqAppend.Header.Set(HeaderInfiniteScrollMergeIntent, "append")
	pageAppend, err := im.buildPage(reqAppend, "Posts", Props{
		"inlineScroll": Scroll([]string{"s2"}, ScrollMetadata{PageName: "p", CurrentPage: 2}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(pageAppend.MergeProps, []string{"inlineScroll"}) {
		t.Fatalf("expected inlineScroll in MergeProps on append intent, got %v", pageAppend.MergeProps)
	}

	// Verify ScrollMetadata serializes nil fields as JSON null.
	rawJSON, err := json.Marshal(page.ScrollProps["ctxFeed"])
	if err != nil {
		t.Fatal(err)
	}
	if string(rawJSON) != `{"pageName":"feedPage","previousPage":null,"nextPage":2,"currentPage":1}` {
		t.Fatalf("unexpected ScrollMetadata JSON: %s", rawJSON)
	}
}

func TestOncePropsWithHeadersAndCombinations(t *testing.T) {
	im := newPropsTestInertia()
	exp := time.Unix(1700000000, 0)
	calls := 0

	// 1. Initial load includes onceProps metadata and evaluates value.
	req1 := httptest.NewRequest(http.MethodGet, "/", nil)
	ctx := req1.Context()
	ctx = im.WithOnceProp(ctx, "plans", func() any { calls++; return []string{"pro"} }, nil, OnceAs("billingPlans"), OnceUntil(exp))
	ctx = im.WithDeferredProp(ctx, "deferredOnce", func() any { calls++; return "def" })
	ctx = im.WithOnce(ctx, "deferredOnce")
	ctx = im.WithOnce(ctx, "inlineOnce", OnceAs("customInline"), OnceUntil(exp), OnceFresh(true))
	req1 = req1.WithContext(ctx)

	page1, err := im.buildPage(req1, "Home", Props{
		"inlineOnce":   "fresh-val",
		"inlineHelper": Once("helper-val"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("expected 1 eval call (deferred not evaled), got %d", calls)
	}
	if page1.OnceProps["billingPlans"].Prop != "plans" ||
		*page1.OnceProps["billingPlans"].ExpiresAt != exp.UnixMilli() ||
		page1.OnceProps["deferredOnce"].Prop != "deferredOnce" ||
		page1.OnceProps["inlineHelper"].Prop != "inlineHelper" {
		t.Fatalf("unexpected onceProps: %+v", page1.OnceProps)
	}
	if !slices.Equal(page1.DeferredProps["default"], []string{"deferredOnce"}) {
		t.Fatalf("expected deferredOnce in deferredProps, got %v", page1.DeferredProps)
	}

	// 2. Subsequent visit with X-Inertia-Except-Once-Props skips cached props,
	//    except OnceFresh(true).
	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2 = req2.WithContext(ctx)
	req2.Header.Set(HeaderInertia, "true")
	req2.Header.Set(HeaderExceptOnceProps, "billingPlans, deferredOnce, customInline")

	page2, err := im.buildPage(req2, "Home", Props{
		"inlineOnce": "fresh-val",
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("expected cached once prop not to re-evaluate, got calls=%d", calls)
	}
	if _, ok := page2.Props["plans"]; ok {
		t.Fatal("expected plans omitted due to X-Inertia-Except-Once-Props")
	}
	if len(page2.DeferredProps) != 0 {
		t.Fatalf("expected deferredOnce omitted from deferredProps when cached, got %+v", page2.DeferredProps)
	}
	if page2.Props["inlineOnce"] != "fresh-val" {
		t.Fatalf("expected OnceFresh(true) prop to still evaluate, got %+v", page2.Props)
	}

	// 3. Explicit partial reload overrides X-Inertia-Except-Once-Props.
	req3 := httptest.NewRequest(http.MethodGet, "/", nil)
	req3 = req3.WithContext(ctx)
	req3.Header.Set(HeaderInertia, "true")
	req3.Header.Set(HeaderPartialComponent, "Home")
	req3.Header.Set(HeaderPartialData, "plans")
	req3.Header.Set(HeaderExceptOnceProps, "billingPlans")

	page3, err := im.buildPage(req3, "Home", nil)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || page3.Props["plans"] == nil {
		t.Fatalf("expected explicit partial reload to re-evaluate once prop, calls=%d props=%+v", calls, page3.Props)
	}
}

func TestErrorsFlashAndHistorySettings(t *testing.T) {
	im := newPropsTestInertia()
	im.SetEncryptHistory(true)
	im.ShareProp("errors", map[string]string{"shared": "err"})

	// WithErrorProp replaces shared errors; X-Inertia-Error-Bag scopes them.
	req1 := httptest.NewRequest(http.MethodPost, "/users", nil)
	req1.Header.Set(HeaderErrorBag, "createUser")
	ctx := req1.Context()
	ctx = im.WithErrorProp(ctx, "email", "required")
	ctx = im.WithFlash(ctx, "notice", "Saved")
	ctx = im.WithClearHistory(ctx, true)
	ctx = im.WithEncryptHistory(ctx, false)
	ctx = im.WithPreserveFragment(ctx, true)
	req1 = req1.WithContext(ctx)

	page1, err := im.buildPage(req1, "Users", nil)
	if err != nil {
		t.Fatal(err)
	}
	bagged, ok := page1.Props["errors"].(map[string]any)
	if !ok {
		t.Fatalf("expected bagged errors map, got %T", page1.Props["errors"])
	}
	inner, ok := bagged["createUser"].(map[string]any)
	if !ok || inner["email"] != "required" {
		t.Fatalf("unexpected bagged errors: %+v", bagged)
	}
	if page1.Flash["notice"] != "Saved" || !page1.ClearHistory || page1.EncryptHistory || !page1.PreserveFragment {
		t.Fatalf("unexpected page flags/flash: %+v", page1)
	}

	// Without ErrorBag header, errors are flat; inline errors override WithErrorProp.
	req2 := httptest.NewRequest(http.MethodPost, "/users", nil)
	req2 = req2.WithContext(im.WithErrorProp(req2.Context(), "name", "too short"))
	page2, err := im.buildPage(req2, "Users", nil)
	if err != nil {
		t.Fatal(err)
	}
	flat, ok := page2.Props["errors"].(map[string]any)
	if !ok || flat["name"] != "too short" || !page2.EncryptHistory {
		t.Fatalf("unexpected flat errors or default encryptHistory: %+v", page2)
	}

	page3, err := im.buildPage(req2, "Users", Props{"errors": map[string]string{"inline": "wins"}})
	if err != nil {
		t.Fatal(err)
	}
	if inlineErr, ok := page3.Props["errors"].(map[string]string); !ok || inlineErr["inline"] != "wins" {
		t.Fatalf("expected inline errors to override WithErrorProp, got %#v", page3.Props["errors"])
	}

	// Error paths in WithErrorProp and WithFlash lazy evaluators.
	boom := errors.New("eval failed")
	reqErrProp := httptest.NewRequest(http.MethodGet, "/", nil)
	reqErrProp = reqErrProp.WithContext(im.WithErrorProp(reqErrProp.Context(), "x", func() (any, error) { return nil, boom }))
	if _, err := im.buildPage(reqErrProp, "Home", nil); !errors.Is(err, boom) {
		t.Fatalf("expected error from WithErrorProp eval, got %v", err)
	}

	reqFlashErr := httptest.NewRequest(http.MethodGet, "/", nil)
	reqFlashErr = reqFlashErr.WithContext(im.WithFlash(reqFlashErr.Context(), "x", func() (any, error) { return nil, boom }))
	if _, err := im.buildPage(reqFlashErr, "Home", nil); !errors.Is(err, boom) {
		t.Fatalf("expected error from WithFlash eval, got %v", err)
	}
}

func TestHeaderHelpersAndRawTemplateValue(t *testing.T) {
	reqEmpty := httptest.NewRequest(http.MethodGet, "/", nil)
	reqEmpty.Header.Set(HeaderPartialData, " , ")
	if got := parseHeaderSet(reqEmpty, HeaderPartialData); got != nil {
		t.Fatalf("expected nil for whitespace-only header, got %v", got)
	}

	if rawTemplateValue(nil) != "" {
		t.Error("expected empty for nil")
	}
	if rawTemplateValue(template.HTML("<b>hi</b>")) != "<b>hi</b>" {
		t.Error("expected template.HTML passthrough")
	}
	if rawTemplateValue("<i>hi</i>") != "<i>hi</i>" {
		t.Error("expected string conversion")
	}
	if rawTemplateValue([]string{"<a>", "<b>"}) != "<a>\n<b>" {
		t.Error("expected []string join")
	}
	if rawTemplateValue(123) != "123" {
		t.Error("expected fmt.Sprint fallback")
	}
}
