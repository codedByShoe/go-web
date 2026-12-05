package inertia

import (
	"context"
	"maps"
	"time"
)

// Props holds component properties passed to Render or Response.
type Props map[string]any

type propKind uint8

const (
	propNormal propKind = iota
	propAlways
	propOptional
	propDeferred
)

type mergeKind uint8

const (
	mergeNone mergeKind = iota
	mergeAppend
	mergeDeep
	mergePrepend
)

// OptionalProp wraps a prop that is only evaluated and included when
// explicitly requested in a partial reload.
type OptionalProp struct {
	val any
}

// Optional marks val as an optional prop. Functions are evaluated lazily only
// when requested.
func Optional(val any) OptionalProp {
	return OptionalProp{val: val}
}

// AlwaysProp wraps a prop that is always evaluated and included in responses,
// even during partial reloads.
type AlwaysProp struct {
	val any
}

// Always marks val as an always-included prop.
func Always(val any) AlwaysProp {
	return AlwaysProp{val: val}
}

// DeferredProp wraps a prop that is omitted on initial visits and fetched
// asynchronously by the client in a subsequent partial reload.
type DeferredProp struct {
	val    any
	group  string
	rescue bool
}

// Defer marks val as a deferred prop in group (defaulting to "default").
func Defer(val any, group ...string) DeferredProp {
	return DeferredProp{
		val:   val,
		group: resolveGroup(group...),
	}
}

// RescuedDefer marks val as a deferred prop whose evaluation error during a
// partial reload omits the prop and records its key in rescuedProps instead of
// failing the render.
func RescuedDefer(val any, group ...string) DeferredProp {
	return DeferredProp{
		val:    val,
		group:  resolveGroup(group...),
		rescue: true,
	}
}

func resolveGroup(group ...string) string {
	if len(group) > 0 && group[0] != "" {
		return group[0]
	}
	return "default"
}

// MergeOption configures a MergeProp or ScrollProp.
type MergeOption func(*mergeConfig)

type mergeConfig struct {
	matchOn []string
}

// MatchOn configures key paths used to match and update existing items when
// merging array props on the client.
func MatchOn(keys ...string) MergeOption {
	return func(cfg *mergeConfig) {
		for _, k := range keys {
			if k != "" {
				cfg.matchOn = append(cfg.matchOn, k)
			}
		}
	}
}

// MergeProp wraps a prop whose data should be merged with existing client state.
type MergeProp struct {
	val     any
	mode    mergeKind
	matchOn []string
}

func newMergeProp(val any, mode mergeKind, opts ...MergeOption) MergeProp {
	var cfg mergeConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return MergeProp{
		val:     val,
		mode:    mode,
		matchOn: cfg.matchOn,
	}
}

// Merge marks val as an append-merged prop.
func Merge(val any, opts ...MergeOption) MergeProp {
	return newMergeProp(val, mergeAppend, opts...)
}

// DeepMerge marks val as a deeply merged prop.
func DeepMerge(val any, opts ...MergeOption) MergeProp {
	return newMergeProp(val, mergeDeep, opts...)
}

// Prepend marks val as a prepend-merged prop.
func Prepend(val any, opts ...MergeOption) MergeProp {
	return newMergeProp(val, mergePrepend, opts...)
}

// OnceOption configures a OnceProp or WithOnce modifier.
type OnceOption func(*onceConfig)

type onceConfig struct {
	key       string
	expiresAt *int64
	fresh     bool
}

// OnceAs sets a custom cache key for a once prop instead of the prop name.
func OnceAs(key string) OnceOption {
	return func(cfg *onceConfig) {
		cfg.key = key
	}
}

// OnceUntil sets an absolute expiration timestamp for a once prop.
func OnceUntil(t time.Time) OnceOption {
	return func(cfg *onceConfig) {
		ms := t.UnixMilli()
		cfg.expiresAt = &ms
	}
}

// OnceFresh forces a once prop to be re-evaluated even if present in
// X-Inertia-Except-Once-Props.
func OnceFresh(fresh bool) OnceOption {
	return func(cfg *onceConfig) {
		cfg.fresh = fresh
	}
}

// OnceProp wraps a prop that the client caches across visits.
type OnceProp struct {
	val       any
	key       string
	expiresAt *int64
	fresh     bool
}

// Once marks val as a once-cached prop.
func Once(val any, opts ...OnceOption) OnceProp {
	cfg := buildOnceConfig(opts...)
	return OnceProp{
		val:       val,
		key:       cfg.key,
		expiresAt: cfg.expiresAt,
		fresh:     cfg.fresh,
	}
}

func buildOnceConfig(opts ...OnceOption) onceConfig {
	var cfg onceConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return cfg
}

// ScrollMetadata describes pagination state for infinite-scroll props.
type ScrollMetadata struct {
	PageName     string `json:"pageName"`
	PreviousPage any    `json:"previousPage"`
	NextPage     any    `json:"nextPage"`
	CurrentPage  any    `json:"currentPage"`
}

// ScrollProp wraps a prop carrying infinite-scroll pagination metadata and
// merge behavior.
type ScrollProp struct {
	val     any
	meta    ScrollMetadata
	mode    mergeKind
	matchOn []string
}

// Scroll marks val as an infinite-scroll prop with pagination metadata.
func Scroll(val any, meta ScrollMetadata, opts ...MergeOption) ScrollProp {
	var cfg mergeConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return ScrollProp{
		val:     val,
		meta:    meta,
		mode:    mergeAppend,
		matchOn: cfg.matchOn,
	}
}

type propConfig struct {
	val           any
	kind          propKind
	group         string
	rescue        bool
	mergeMode     mergeKind
	matchOn       []string
	hasOnce       bool
	onceKey       string
	onceExpiresAt *int64
	onceFresh     bool
	hasScroll     bool
	scrollMeta    ScrollMetadata
}

func normalizeProp(key string, raw any) propConfig {
	cfg := propConfig{val: raw}
	switch p := raw.(type) {
	case OptionalProp:
		cfg.val = p.val
		cfg.kind = propOptional
	case AlwaysProp:
		cfg.val = p.val
		cfg.kind = propAlways
	case DeferredProp:
		cfg.val = p.val
		cfg.kind = propDeferred
		cfg.group = p.group
		cfg.rescue = p.rescue
	case MergeProp:
		cfg.val = p.val
		cfg.mergeMode = p.mode
		cfg.matchOn = p.matchOn
	case OnceProp:
		cfg.val = p.val
		cfg.hasOnce = true
		cfg.onceKey = p.key
		cfg.onceExpiresAt = p.expiresAt
		cfg.onceFresh = p.fresh
	case ScrollProp:
		cfg.val = p.val
		cfg.mergeMode = p.mode
		cfg.matchOn = p.matchOn
		cfg.hasScroll = true
		cfg.scrollMeta = p.meta
	}
	if cfg.onceKey == "" {
		cfg.onceKey = key
	}
	return cfg
}

func evalValue(ctx context.Context, val any) (any, error) {
	switch fn := val.(type) {
	case func() any:
		return fn(), nil
	case func() (any, error):
		return fn()
	case func(context.Context) any:
		return fn(ctx), nil
	case func(context.Context) (any, error):
		return fn(ctx)
	default:
		return val, nil
	}
}

type contextKey uint8

const (
	ctxPropsKey contextKey = iota
	ctxViewDataKey
	ctxErrorsKey
	ctxOnceKey
	ctxScrollKey
	ctxFlashKey
	ctxClearHistoryKey
	ctxEncryptHistoryKey
	ctxPreserveFragmentKey
	ctxRootTemplateKey
)

func setContextMap[V any](ctx context.Context, key contextKey, k string, v V) context.Context {
	existing, _ := ctx.Value(key).(map[string]V)
	cloned := make(map[string]V, len(existing)+1)
	maps.Copy(cloned, existing)
	cloned[k] = v
	return context.WithValue(ctx, key, cloned)
}

func getContextMap[V any](ctx context.Context, key contextKey) map[string]V {
	m, _ := ctx.Value(key).(map[string]V)
	return m
}
