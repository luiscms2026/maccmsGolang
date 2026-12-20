package payshell

import "fmt"

// Props is the typed nested props object (p = props|default({})). Both fields
// are plain strings: an empty string means "unset", and the effective values
// are resolved at render time through the same default chain as the v11
// template (p.default_tab|default(pay_default_tab|default('recharge')) and
// p.variant|default('default'), with the template's non-"minimal" -> "default"
// clamp).
type Props struct {
	// DefaultTab is p.default_tab (recharge|upgrade). Empty falls back to the
	// legacy pay_default_tab, then to DefaultTabRecharge. Unlike variant it is
	// NOT clamped at render time — the v11 template only applies |default, so
	// an unknown value passes through to data-default-tab (the sanitizer drops
	// it upstream, which Validate reports).
	DefaultTab string `json:"default_tab,omitempty"`
	// Variant is p.variant (default|minimal). Empty or any value other than
	// "minimal" renders as "default" (the template's `if pay_variant !=
	// 'minimal'` clamp).
	Variant string `json:"variant,omitempty"`
}

// Legacy mirrors the legacy top-level `with` variable the v11 template reads
// for the default_tab fallback: `pay_default_tab`. It is consulted only when
// Props.DefaultTab is empty. The variant has no legacy alias in the template.
type Legacy struct {
	PayDefaultTab string `json:"pay_default_tab,omitempty"`
}

// DefaultProps returns the component.json props defaults, mirroring
// fixtures/default.json {default_tab: "recharge", variant: "default"}.
func DefaultProps() Props {
	return Props{
		DefaultTab: DefaultTabDefault,
		Variant:    VariantDefaultProp,
	}
}

// Validate performs a strict schema check on the designer-facing props. It
// mirrors the drop conditions of the v11 props sanitizer: a default_tab not in
// {recharge, upgrade} is dropped (enum), and a variant not in {default,
// minimal} is dropped (enum). Both are data-loss signals, so they are reported
// as errors rather than silently clamped. An empty value is valid here — the
// template treats it as unset and falls back to the default chain.
func (p Props) Validate() error {
	if p.DefaultTab != "" && p.DefaultTab != DefaultTabRecharge && p.DefaultTab != DefaultTabUpgrade {
		return fmt.Errorf("pay_shell: default_tab %q not in [%s, %s]", p.DefaultTab, DefaultTabRecharge, DefaultTabUpgrade)
	}
	if p.Variant != "" && p.Variant != VariantDefault && p.Variant != VariantMinimal {
		return fmt.Errorf("pay_shell: variant %q not in [%s, %s]", p.Variant, VariantDefault, VariantMinimal)
	}
	return nil
}

// DefaultConfig returns the kit defaults: the component.json props
// (default_tab recharge, variant default), no legacy aliases and no resolvers.
func DefaultConfig() Config {
	return Config{
		Props: DefaultProps(),
	}
}
