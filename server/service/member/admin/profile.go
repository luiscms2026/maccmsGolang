package admin

import (
	"context"
)

// ProfileInput is the `PUT /admin/users/{id}` payload (v11 AdminUserService::
// updateProfile, 19S). A nil pointer means "not submitted" (keep the current
// value); the eight profile fields are partial-updated. status/password/
// group_ids/vip_end_at/points are intentionally absent (each has its own
// dedicated endpoint).
type ProfileInput struct {
	Name     *string
	NickName *string
	QQ       *string
	Email    *string
	Phone    *string
	Portrait *string
	Question *string
	Answer   *string
}

// ProfileFields is the resolved set of profile columns to write. A nil pointer
// means "not submitted" — the store leaves that column unchanged (partial
// update, v11 updateProfile builds $attributes with only the submitted keys).
type ProfileFields struct {
	Name     *string
	NickName *string
	QQ       *string
	Email    *string
	Phone    *string
	Portrait *string
	Question *string
	Answer   *string
}

// UpdateProfile applies a partial profile edit (v11 updateProfile): absent keys
// keep the current value; a submitted name is re-checked against the uk_name
// unique index (excluding self, user_name_duplicate); the write-only portrait/
// question/answer columns are written but never read back. It returns the
// refreshed detail.
func (s *Service) UpdateProfile(ctx context.Context, id uint32, in ProfileInput) (*UserDetail, error) {
	if _, found, err := s.store.Find(ctx, id); err != nil {
		return nil, err
	} else if !found {
		return nil, ErrNotFound
	}

	var p ProfileFields

	if in.Name != nil {
		name, e := assertGuardedName(*in.Name)
		if e != nil {
			return nil, e
		}
		taken, e := s.store.NameTakenExcluding(ctx, name, id)
		if e != nil {
			return nil, e
		}
		if taken {
			return nil, ErrUserNameDuplicate
		}
		p.Name = &name
	}
	if in.NickName != nil {
		if name, e := assertNickName(*in.NickName); e != nil {
			return nil, e
		} else {
			p.NickName = &name
		}
	}
	if in.QQ != nil {
		if qq, e := assertDigits(*in.QQ, 5, 15); e != nil {
			return nil, e
		} else {
			p.QQ = &qq
		}
	}
	if in.Email != nil {
		if email, e := assertEmail(*in.Email); e != nil {
			return nil, e
		} else {
			p.Email = &email
		}
	}
	if in.Phone != nil {
		if phone, e := assertDigits(*in.Phone, 5, 20); e != nil {
			return nil, e
		} else {
			p.Phone = &phone
		}
	}
	if in.Portrait != nil {
		if portrait, e := assertText255(*in.Portrait); e != nil {
			return nil, e
		} else {
			p.Portrait = &portrait
		}
	}
	if in.Question != nil {
		if question, e := assertText255(*in.Question); e != nil {
			return nil, e
		} else {
			p.Question = &question
		}
	}
	if in.Answer != nil {
		if answer, e := assertText255(*in.Answer); e != nil {
			return nil, e
		} else {
			p.Answer = &answer
		}
	}

	if err := s.store.UpdateProfile(ctx, id, p); err != nil {
		return nil, err
	}
	return s.Detail(ctx, id)
}
