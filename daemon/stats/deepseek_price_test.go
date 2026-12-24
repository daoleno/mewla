package stats

import (
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/modelfacts"
)

// The catalog's rates price DeepSeek, also a model no table here knows; the
// peak hours, which the catalog has no word for, still cost double.
func TestDeepSeekIsPricedFromTheCatalog(t *testing.T) {
	catalog, err := modelfacts.Parse([]byte(`{"deepseek":{"models":{
		"deepseek-v4-flash":{"cost":{"input":0.15,"output":0.6,"cache_read":0.003}},
		"deepseek-flash":{"name":"DeepSeek Flash","cost":{"input":0.15,"output":0.6,"cache_read":0.003}}}}}`), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	fetched, err := pricingFromCatalog(catalog)
	if err != nil {
		t.Fatal(err)
	}
	prices.mu.Lock()
	before := prices.models
	prices.models = mergeProviderPricing(retiredProviderPricing(), fetched)
	prices.mu.Unlock()
	t.Cleanup(func() { prices.mu.Lock(); prices.models = before; prices.mu.Unlock() })

	offPeak, peak := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC), time.Date(2026, 12, 24, 7, 0, 0, 0, time.UTC)
	for _, model := range []string{"deepseek-v4-flash", "deepseek-flash"} {
		if got, ok := computeProviderKnownCost("deepseek", model, offPeak, 1e6, 1e6, 1e6, 1e6); !ok || !piClose(got, 0.15*2+0.6+0.003) {
			t.Errorf("%s off-peak = %v, %v", model, got, ok)
		}
		if got, ok := computeProviderKnownCost("deepseek", model, peak, 1e6, 1e6, 1e6, 1e6); !ok || !piClose(got, 2*(0.15*2+0.6+0.003)) {
			t.Errorf("%s peak = %v, %v", model, got, ok)
		}
	}
}
