package actorpage

import (
	"context"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

// overlay reproduces v11 pick / ContentI18nOverlay::text for the final display
// value: a non-empty translation replaces the main-table value, an absent or
// empty translation keeps the original (the *_fallback flags are not part of
// the resolve.ActorCard contract, so only the resolved text is projected).
func overlay(translated, original string) string {
	if translated == "" {
		return original
	}
	return translated
}

// overlayNames reproduces v11 ContentI18nOverlay::names: a non-empty
// comma-separated translation replaces the whole name list (trimmed, empties
// dropped); otherwise the original list is kept.
func overlayNames(translated string, original []string) []string {
	if translated == "" {
		return original
	}
	parts := strings.Split(translated, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return original
	}
	return out
}

// pickText returns the default-language value when useDefault, otherwise the
// translation (empty translation -> default value). Used by the vod-name
// lookup where the language switch is explicit.
func pickText(useDefault bool, def, translated string) string {
	if useDefault || translated == "" {
		return def
	}
	return translated
}

// i18nName returns the vod_i18n name column ("" when the row is absent — the
// zero value of vodI18nRow).
func i18nName(tr vodI18nRow) string { return tr.Name }

// projectActors projects the list rows into resolve.ActorCard items, applying
// the language overlay (name/alias/blurb; the list keeps remarks/area in the
// main-table form, matching v11 formatListItem).
func (s *Service) projectActors(ctx context.Context, rows []actorRow, lang string) ([]resolve.ActorCard, error) {
	ids := make([]uint32, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	i18n, err := s.actorI18n(ctx, ids, lang)
	if err != nil {
		return nil, err
	}

	out := make([]resolve.ActorCard, 0, len(rows))
	for _, r := range rows {
		// The server generates the actor detail URL (url_rule.actor → default
		// theme) and the play URL (url_rule.play → kanju/lulu content_card), both
		// language-prefixed, so a custom url_rule or id_mode is honoured instead
		// of a hardcoded template fallback.
		actorPath, err := s.actorContentPath(ctx, r)
		if err != nil {
			return nil, err
		}
		playPath, err := s.playContentPath(ctx, r.ID)
		if err != nil {
			return nil, err
		}
		card := s.cardFromActor(r, i18n[r.ID], actorPath, false, nil, nil)
		card.URL = s.langPrefix(lang) + card.URL
		card.PlayURL = s.langPrefix(lang) + playPath
		out = append(out, card)
	}
	return out, nil
}

// projectActor projects one detail actor row into a resolve.ActorCard,
// including the i18n overlay, the extension-class names and the tag names.
func (s *Service) projectActor(ctx context.Context, row actorRow, lang, contentPath string) (*resolve.ActorCard, error) {
	i18n, err := s.actorI18n(ctx, []uint32{row.ID}, lang)
	if err != nil {
		return nil, err
	}
	classes, err := s.classNames(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	tags, err := s.tagNames(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	card := s.cardFromActor(row, i18n[row.ID], contentPath, true, classes, tags)
	return &card, nil
}

// cardFromActor builds one actor card. For list cards (detail=false) the
// remarks/area stay in the main-table form; for detail cards they are overlaid
// by the translation and the remaining detail fields are filled.
func (s *Service) cardFromActor(row actorRow, tr actorI18nRow, contentPath string, detail bool, classes, tags []string) resolve.ActorCard {
	card := resolve.ActorCard{
		ID:     int64(row.ID),
		TypeID: int64(row.TypeID),
		Name:   overlay(tr.Name, row.Name),
		URL:    contentPath,
		Pic:    row.Pic,
		Blurb:  overlay(tr.Blurb, row.Blurb),
		Sex:    row.Sex,
		Alias:  overlay(tr.Alias, row.Alias),
		Up:     int64(row.Up),
	}
	if detail {
		card.Remarks = overlay(tr.Remarks, row.Remarks)
		card.Area = overlay(tr.Area, row.Area)
		card.Content = overlay(tr.Content, row.Content)
		card.BirthArea = overlay(tr.BirthArea, row.BirthArea)
		card.Starsign = overlay(tr.Starsign, row.Starsign)
		card.School = overlay(tr.School, row.School)
		card.Works = overlay(tr.Works, row.Works)
		card.Classes = overlayNames(tr.Class, classes)
		card.Tags = overlayNames(tr.Tag, tags)
		// height/weight/birthday/blood are never overlaid (v11 buildDetail).
		card.Height = row.Height
		card.Weight = row.Weight
		card.Birthday = row.Birthday
		card.Blood = row.Blood
	} else {
		card.Remarks = row.Remarks
		card.Area = row.Area
	}
	return card
}

// projectRelatedVod projects one visible vod row into an ActorCard for the
// 相关作品 list.
func (s *Service) projectRelatedVod(ctx context.Context, row vodRow, tr vodI18nRow) (resolve.ActorCard, error) {
	path, err := s.vodContentPath(ctx, row)
	if err != nil {
		return resolve.ActorCard{}, err
	}
	year := ""
	if row.Year > 0 {
		year = strconv.FormatUint(uint64(row.Year), 10)
	}
	return resolve.ActorCard{
		ID:       int64(row.ID),
		TypeID:   int64(row.TypeID),
		Name:     overlay(tr.Name, row.Name),
		URL:      path,
		Pic:      row.Pic,
		PicThumb: row.PicThumb,
		Remarks:  overlay(tr.Remarks, row.Remarks),
		Area:     row.Area,
		Year:     year,
	}, nil
}

// projectRole projects one visible role row into an ActorCard for the
// 参演角色 list, carrying the resolved vod_name.
func (s *Service) projectRole(ctx context.Context, row roleRow, tr roleI18nRow, vodName string) (resolve.ActorCard, error) {
	path, err := s.roleContentPath(ctx, row)
	if err != nil {
		return resolve.ActorCard{}, err
	}
	return resolve.ActorCard{
		ID:      int64(row.ID),
		Name:    overlay(tr.Name, row.Name),
		URL:     path,
		Pic:     row.Pic,
		Remarks: overlay(tr.Remarks, row.Remarks),
		VodName: vodName,
	}, nil
}
