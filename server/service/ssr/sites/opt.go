package sites

// Opt is a three-state optional value for partial-update inputs, mirroring
// v11's `array_key_exists($key, $data)` + `$data[$key] === null` distinction:
// a field is absent (not submitted), null (submitted as explicit null), or a
// concrete value. DomainService::buildAttributes and SiteService::
// buildAttributes rely on this to implement "absent → keep existing/default,
// explicit null → 422 (except bind_id for site/mobile)" exactly like PHP.
type Opt[T any] struct {
	set   bool
	valid bool
	value T
}

// Absent returns an Opt marking the field "not submitted".
func Absent[T any]() Opt[T] { return Opt[T]{} }

// Null returns an Opt marking the field "submitted as explicit null".
func Null[T any]() Opt[T] { return Opt[T]{set: true} }

// Some returns an Opt carrying a concrete value.
func Some[T any](v T) Opt[T] { return Opt[T]{set: true, valid: true, value: v} }

// Present reports whether the field was submitted (as null or a value).
func (o Opt[T]) Present() bool { return o.set }

// IsNull reports whether the field was submitted as explicit null.
func (o Opt[T]) IsNull() bool { return o.set && !o.valid }

// Value returns the concrete value and whether one is present.
func (o Opt[T]) Value() (T, bool) { return o.value, o.valid }
