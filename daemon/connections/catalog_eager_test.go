package connections

// Tests read the catalog registries directly; load them up front as package
// init did before they became lazy.
func init() { ensureCatalog() }
