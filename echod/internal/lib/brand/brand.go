// Package brand is what this fork calls itself where a person reads it: the product name with the
// edition under it. The technical names stay TECHO5 (paths, services, the add-on API, update checks),
// so that merges with the original and add-ons keep working; only what is drawn or written for a
// reader goes through here.
package brand

// Product is the name the original project goes by.
const Product = "TECHO5"

// Edition is the line under the name wherever the name is drawn as a logo or a heading. It is written
// here and nowhere else (brand_test.go).
const Edition = "Jarvis Edition"

// Name is the product name with its edition, as one phrase.
func Name() string { return Product + " " + Edition }
