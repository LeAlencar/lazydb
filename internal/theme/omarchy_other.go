//go:build !linux || android

package theme

func omarchyTheme() (Theme, bool) { return Theme{}, false }
