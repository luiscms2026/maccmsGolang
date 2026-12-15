package sources

// AllocateSequence mirrors v11 SequenceNumberAllocator::allocate
// (app/common/service/content/SequenceNumberAllocator.php): it keeps
// explicitly-given sequence numbers untouched (preserving gaps), and fills the
// missing ones starting from (max(explicit)+1), skipping values already used.
//
// given holds the explicit value at each index, or 0 when the entry did not
// provide one. Valid sequence values are in [1, max], so 0 is unambiguous as
// "absent" and can never collide with a valid explicit value. The result has
// the same length and order as given.
//
// Rules (v11):
//   - a duplicated explicit value is a validation_failed (the caller performs
//     the per-value range/type check before calling; this function only owns
//     "dedup + fill the blanks");
//   - the start value is decided once from the whole batch's explicit values,
//     not scan-forward per entry — so [1, 0, 3, 0] yields [1, 4, 3, 5], not
//     [1, 2, 3, 4];
//   - a fill that would exceed max is a validation_failed.
func AllocateSequence(given []int, max int) ([]int, error) {
	used := make(map[int]struct{}, len(given))
	for _, v := range given {
		if v == 0 {
			continue
		}
		if _, dup := used[v]; dup {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}
		used[v] = struct{}{}
	}

	next := 1
	for v := range used {
		if v+1 > next {
			next = v + 1
		}
	}

	result := make([]int, len(given))
	for i, v := range given {
		if v != 0 {
			result[i] = v
			continue
		}
		for {
			if _, taken := used[next]; !taken {
				break
			}
			next++
		}
		if next > max {
			return nil, &ValidationError{Code: CodeValidationFailed}
		}
		used[next] = struct{}{}
		result[i] = next
		next++
	}
	return result, nil
}
