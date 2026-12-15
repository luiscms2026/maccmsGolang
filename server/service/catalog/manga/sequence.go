package manga

import (
	"errors"
	"fmt"
)

// Sentinel errors returned by the sequence allocation and chapter
// normalization logic. The HTTP adapter maps each of these to the v11
// `validation_failed` (422) machine code, mirroring MangaService's 422 on
// invalid or duplicate sid/nid.
var (
	// ErrSequenceOutOfRange is returned when an explicit sid/nid falls outside
	// [1, max].
	ErrSequenceOutOfRange = errors.New("manga: sequence number out of range")
	// ErrDuplicateSequence is returned when the same explicit sequence number
	// is given more than once in one batch.
	ErrDuplicateSequence = errors.New("manga: duplicate sequence number")
	// ErrSequenceOverflow is returned when allocating a missing number would
	// exceed max.
	ErrSequenceOverflow = errors.New("manga: sequence number overflow")
)

// Allocate resolves a batch of sequence numbers for the "kept numbers must not
// be renumbered" case (play/download lines, manga chapter sources and
// chapters). It mirrors v11 SequenceNumberAllocator::allocate:
//
//   - explicit (non-nil) values must be unique within the batch, otherwise
//     ErrDuplicateSequence is returned;
//   - missing (nil) values are assigned in order starting from
//     max(explicit)+1, skipping already-taken values;
//   - if an assignment would exceed max, ErrSequenceOverflow is returned;
//   - an all-missing batch resolves to 1..n.
//
// The caller is responsible for validating each explicit value's range before
// calling Allocate; this function only handles de-duplication and gap filling
// (matching the PHP split where different call sites validate at different
// times).
func Allocate(given []*int, max int) ([]int, error) {
	used := make(map[int]struct{}, len(given))
	maxUsed := 0
	for _, v := range given {
		if v == nil {
			continue
		}
		if _, dup := used[*v]; dup {
			return nil, fmt.Errorf("%w: %d", ErrDuplicateSequence, *v)
		}
		used[*v] = struct{}{}
		if *v > maxUsed {
			maxUsed = *v
		}
	}

	next := 1
	if maxUsed > 0 {
		next = maxUsed + 1
	}

	out := make([]int, 0, len(given))
	for _, v := range given {
		if v != nil {
			out = append(out, *v)
			continue
		}
		for {
			if _, taken := used[next]; !taken {
				break
			}
			next++
		}
		if next > max {
			return nil, fmt.Errorf("%w: max %d", ErrSequenceOverflow, max)
		}
		used[next] = struct{}{}
		out = append(out, next)
		next++
	}
	return out, nil
}
