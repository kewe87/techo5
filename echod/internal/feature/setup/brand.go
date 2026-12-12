package setup

import "github.com/HuskerMinion/techo5/echod/internal/lib/brand"

// pageTitle is the browser tab's title: the catalog's own, in the page's language, then the edition.
func pageTitle() string { return tr("web_page_title") + " · " + brand.Edition }

// setupSub is the line under the device's name at the top of the page: Setup, in the page's language,
// and the product with its edition.
func setupSub() string { return tr("web_setup") + " · " + brand.Name() }
