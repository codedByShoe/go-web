package inertia

import (
	"maps"
	"net/http"
	"slices"
)

// OncePropMeta describes a cached once prop in the Inertia page payload.
type OncePropMeta struct {
	Prop      string `json:"prop"`
	ExpiresAt *int64 `json:"expiresAt"`
}

// Page represents the Inertia protocol page object serialized into HTML root
// templates and JSON XHR responses.
type Page struct {
	Component        string                    `json:"component"`
	Props            Props                     `json:"props"`
	URL              string                    `json:"url"`
	Version          string                    `json:"version"`
	EncryptHistory   bool                      `json:"encryptHistory,omitempty"`
	ClearHistory     bool                      `json:"clearHistory,omitempty"`
	PreserveFragment bool                      `json:"preserveFragment,omitempty"`
	DeferredProps    map[string][]string       `json:"deferredProps,omitempty"`
	RescuedProps     []string                  `json:"rescuedProps,omitempty"`
	MergeProps       []string                  `json:"mergeProps,omitempty"`
	DeepMergeProps   []string                  `json:"deepMergeProps,omitempty"`
	PrependProps     []string                  `json:"prependProps,omitempty"`
	MatchPropsOn     []string                  `json:"matchPropsOn,omitempty"`
	OnceProps        map[string]OncePropMeta   `json:"onceProps,omitempty"`
	ScrollProps      map[string]ScrollMetadata `json:"scrollProps,omitempty"`
	Flash            map[string]any            `json:"flash,omitempty"`
}

func (i *Inertia) buildPage(r *http.Request, component string, inlineProps Props) (*Page, error) {
	ctx := r.Context()

	i.mu.RLock()
	sharedProps := maps.Clone(i.sharedProps)
	version := i.version
	encryptHistory := i.encryptHistory
	i.mu.RUnlock()

	combined := make(Props)
	maps.Copy(combined, sharedProps)
	maps.Copy(combined, getContextMap[any](ctx, ctxPropsKey))

	if errProps := getContextMap[any](ctx, ctxErrorsKey); len(errProps) > 0 {
		evaluatedErrors := make(map[string]any, len(errProps))
		for k, v := range errProps {
			evaled, err := evalValue(ctx, v)
			if err != nil {
				return nil, err
			}
			evaluatedErrors[k] = evaled
		}
		if bag := r.Header.Get(HeaderErrorBag); bag != "" {
			combined["errors"] = map[string]any{bag: evaluatedErrors}
		} else {
			combined["errors"] = evaluatedErrors
		}
	}

	maps.Copy(combined, inlineProps)

	onceOverrides := getContextMap[onceConfig](ctx, ctxOnceKey)
	scrollOverrides := getContextMap[ScrollMetadata](ctx, ctxScrollKey)

	isPartial := IsPartialRequest(r, component)
	onlySet := parseHeaderSet(r, HeaderPartialData)
	exceptSet := parseHeaderSet(r, HeaderPartialExcept)
	exceptOnceSet := parseHeaderSet(r, HeaderExceptOnceProps)
	resetSet := parseHeaderSet(r, HeaderReset)
	scrollIntent := r.Header.Get(HeaderInfiniteScrollMergeIntent)

	page := &Page{
		Component:      component,
		Props:          make(Props),
		URL:            r.URL.RequestURI(),
		Version:        version,
		EncryptHistory: encryptHistory,
	}

	if clearHistory, ok := ctx.Value(ctxClearHistoryKey).(bool); ok {
		page.ClearHistory = clearHistory
	}
	if encOverride, ok := ctx.Value(ctxEncryptHistoryKey).(bool); ok {
		page.EncryptHistory = encOverride
	}
	if preserveFrag, ok := ctx.Value(ctxPreserveFragmentKey).(bool); ok {
		page.PreserveFragment = preserveFrag
	}
	if flash := getContextMap[any](ctx, ctxFlashKey); len(flash) > 0 {
		evalFlash := make(map[string]any, len(flash))
		for k, v := range flash {
			evaled, err := evalValue(ctx, v)
			if err != nil {
				return nil, err
			}
			evalFlash[k] = evaled
		}
		page.Flash = evalFlash
	}

	keys := make([]string, 0, len(combined))
	for k := range combined {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	for _, key := range keys {
		cfg := normalizeProp(key, combined[key])

		if oc, ok := onceOverrides[key]; ok {
			cfg.hasOnce = true
			if oc.key != "" {
				cfg.onceKey = oc.key
			}
			if oc.expiresAt != nil {
				cfg.onceExpiresAt = oc.expiresAt
			}
			if oc.fresh {
				cfg.onceFresh = true
			}
		}

		if sm, ok := scrollOverrides[key]; ok {
			cfg.hasScroll = true
			cfg.scrollMeta = sm
			if cfg.mergeMode == mergeNone {
				cfg.mergeMode = mergeAppend
			}
		}

		if cfg.hasScroll && scrollIntent != "" {
			switch scrollIntent {
			case "prepend":
				cfg.mergeMode = mergePrepend
			case "append":
				cfg.mergeMode = mergeAppend
			}
		}

		explicitlyRequested := isPartial && onlySet[key]

		switch cfg.kind {
		case propAlways:
			// Always props ignore partial only/except filters.
		case propOptional:
			if !explicitlyRequested || exceptSet[key] {
				continue
			}
		case propDeferred:
			if !isPartial {
				if cfg.hasOnce {
					recordOnceProp(page, cfg.onceKey, key, cfg.onceExpiresAt)
					if exceptOnceSet[cfg.onceKey] && !cfg.onceFresh {
						continue
					}
				}
				if page.DeferredProps == nil {
					page.DeferredProps = make(map[string][]string)
				}
				page.DeferredProps[cfg.group] = append(page.DeferredProps[cfg.group], key)
				continue
			}
			if !explicitlyRequested || exceptSet[key] {
				continue
			}
		default:
			if isPartial {
				if len(onlySet) > 0 && !onlySet[key] {
					continue
				}
				if exceptSet[key] {
					continue
				}
			}
		}

		if cfg.hasOnce {
			recordOnceProp(page, cfg.onceKey, key, cfg.onceExpiresAt)
			if exceptOnceSet[cfg.onceKey] && !cfg.onceFresh && !explicitlyRequested {
				continue
			}
		}

		evaled, err := evalValue(ctx, cfg.val)
		if err != nil {
			if cfg.kind == propDeferred && cfg.rescue {
				page.RescuedProps = append(page.RescuedProps, key)
				continue
			}
			return nil, err
		}

		page.Props[key] = evaled

		if !resetSet[key] {
			switch cfg.mergeMode {
			case mergeAppend:
				page.MergeProps = append(page.MergeProps, key)
			case mergeDeep:
				page.DeepMergeProps = append(page.DeepMergeProps, key)
			case mergePrepend:
				page.PrependProps = append(page.PrependProps, key)
			}
			for _, m := range cfg.matchOn {
				page.MatchPropsOn = append(page.MatchPropsOn, key+"."+m)
			}
		}

		if cfg.hasScroll {
			if page.ScrollProps == nil {
				page.ScrollProps = make(map[string]ScrollMetadata)
			}
			page.ScrollProps[key] = cfg.scrollMeta
		}
	}

	return page, nil
}

func recordOnceProp(page *Page, onceKey, propKey string, expiresAt *int64) {
	if page.OnceProps == nil {
		page.OnceProps = make(map[string]OncePropMeta)
	}
	page.OnceProps[onceKey] = OncePropMeta{
		Prop:      propKey,
		ExpiresAt: expiresAt,
	}
}
