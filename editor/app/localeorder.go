package app

import (
	"cmp"
	"net/http"
	"slices"
	"strings"

	"github.com/romshark/datapages"

	"github.com/romshark/toki/editor/app/template"
)

// The cookie keeps the locale order, joined by localeOrderSep.
const (
	localeOrderCookie = "toki-locale-order"
	localeOrderSep    = "."
)

// EventLocaleOrderChanged is "editor.locale_order_changed"
type EventLocaleOrderChanged struct {
	Order []string `json:"order"`
}

// readLocaleOrder returns the locale order from the cookie of r.
func readLocaleOrder(r *http.Request) []string {
	c, err := r.Cookie(localeOrderCookie)
	if err != nil || c.Value == "" {
		return nil
	}
	return strings.Split(c.Value, localeOrderSep)
}

// setLocaleOrderCookie stores order in the cookie.
func setLocaleOrderCookie(sse datapages.SSE, order []string) error {
	var script strings.Builder
	writeUIPrefCookieScript(&script, localeOrderCookie,
		strings.Join(order, localeOrderSep))
	return sse.ExecuteScript(script.String())
}

// POSTSetLocaleOrder is /set-locale-order/{$}
//
// The sortable locale lists send their item IDs in the new order.
func (a *App) POSTSetLocaleOrder(
	r *http.Request,
	changed datapages.Dispatcher[EventLocaleOrderChanged],
	signals datapages.Signals[struct {
		LocaleOrder []string `json:"localeorder"`
	}],
) error {
	order := make([]string, len(signals.Values.LocaleOrder))
	for i, id := range signals.Values.LocaleOrder {
		locale, ok := template.LocaleOfOrderItemID(id)
		if !ok {
			return datapages.ErrBadRequest
		}
		order[i] = locale
	}
	if !a.isLocaleOrder(order) {
		return datapages.ErrBadRequest
	}
	return changed.Dispatch(EventLocaleOrderChanged{Order: order})
}

// isLocaleOrder reports whether order lists each locale of the catalogs once.
func (a *App) isLocaleOrder(order []string) bool {
	a.lock.Lock()
	defer a.lock.Unlock()

	if len(order) != len(a.catalogs) {
		return false
	}
	for i, locale := range order {
		known := slices.ContainsFunc(a.catalogs, func(c *template.Catalog) bool {
			return c.Locale == locale
		})
		if !known || slices.Contains(order[:i], locale) {
			return false
		}
	}
	return true
}

// localeRank returns the position of locale in order, unlisted locales last.
func localeRank(order []string, locale string) int {
	if i := slices.Index(order, locale); i != -1 {
		return i
	}
	return len(order)
}

// orderedCatalogsLocked returns a copy of a.catalogs sorted by order, see [localeRank].
func (a *App) orderedCatalogsLocked(order []string) []*template.Catalog {
	catalogs := slices.Clone(a.catalogs)
	slices.SortStableFunc(catalogs, func(x, y *template.Catalog) int {
		return cmp.Compare(localeRank(order, x.Locale), localeRank(order, y.Locale))
	})
	return catalogs
}

// copyTIK returns a copy of tk with its messages sorted by localeOrder,
// which a page can render after releasing the App lock.
func copyTIK(tk *template.TIK, localeOrder []string) *template.TIK {
	c := *tk
	c.ICU = slices.Clone(tk.ICU)
	slices.SortStableFunc(c.ICU, func(x, y *template.ICUMessage) int {
		return cmp.Compare(
			localeRank(localeOrder, x.Catalog.Locale),
			localeRank(localeOrder, y.Catalog.Locale))
	})
	return &c
}
