package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/dbq"
	"devops/internal/httpx"
)

// A person's own display preferences (LAUN-235, docs/internal/decisions-T42-themes.md).
// One row per user, install-wide: the theme follows the person across devices
// and orgs. User-private like the remembered views (decisions-T23 #4): own row
// only, no event.

// DefaultTheme is the theme of a person with no row.
const DefaultTheme = "linear"

var themeValues = map[string]bool{"linear": true, "paper": true, "terminal": true}

// Preferences is the answer of the preference routes (decisions-T42, T52, T65).
type Preferences struct {
	// Theme is linear (the default), paper or terminal.
	Theme string `json:"theme"`
	// WhatsNewSeen is the id of the newest "What's new" entry the person has seen (LAUN-213); absent when none.
	WhatsNewSeen *string `json:"whatsNewSeen,omitempty"`
	// HomeView is where the app opens: issues (default), my-issues, inbox, projects or team:KEY (LAUN-297).
	HomeView string `json:"homeView"`
	// FirstDayOfWeek is 0 (Sunday, the default: the order the app always had), 1 (Monday) or 6 (Saturday).
	FirstDayOfWeek int `json:"firstDayOfWeek"`
	// NameDisplay is full (the default) or username.
	NameDisplay string `json:"nameDisplay"`
	// SubmitKey is mod-enter (the default: Cmd or Ctrl plus Enter) or enter.
	SubmitKey string `json:"submitKey"`
	// AutoAssignNew: the new-issue form presets the assignee to the person.
	AutoAssignNew bool `json:"autoAssignNew"`
	// AutoAssignStart: moving an unassigned issue to a started state assigns the person.
	AutoAssignStart bool `json:"autoAssignStart"`
	// FontSize is small, default or large.
	FontSize string `json:"fontSize"`
	// UnderlineLinks underlines links in text.
	UnderlineLinks bool `json:"underlineLinks"`
	// PointerCursor shows the hand cursor over buttons and other clickable controls.
	PointerCursor bool `json:"pointerCursor"`
	// ConvertEmoticons: the web editors turn a typed text emoticon into an emoji (LAUN-354).
	ConvertEmoticons bool `json:"convertEmoticons"`
	// Density is default or compact (shorter list rows).
	Density string `json:"density"`
	// DateFormat is iso (the default: YYYY-MM-DD), dmy (DD/MM/YYYY) or mdy (MM/DD/YYYY) (LAUN-376).
	DateFormat string `json:"dateFormat"`
	// TimeFormat is auto (the browser's), 12h or 24h.
	TimeFormat string `json:"timeFormat"`
	// TimeZone is auto (the browser's zone) or an IANA name such as Europe/London.
	TimeZone string `json:"timeZone"`
	// InboxPrefs are the inbox display options (LAUN-362); absent when none are stored.
	InboxPrefs *InboxPrefs `json:"inboxPrefs,omitempty"`
}

// InboxPrefs are a person's inbox display options (docs/internal/decisions-T133-inbox-follow-ups.md). All
// five fields are required in a PUT; the object replaces the stored one.
type InboxPrefs struct {
	Scope         *string   `json:"scope"`
	PriorityKinds *[]string `json:"priorityKinds"`
	UnreadFirst   *bool     `json:"unreadFirst"`
	GroupBy       *string   `json:"groupBy"`
	Badge         *string   `json:"badge"`
}

var (
	inboxScopes  = map[string]bool{"all": true, "priority": true}
	inboxGroups  = map[string]bool{"none": true, "issue": true, "type": true, "day": true}
	inboxBadges  = map[string]bool{"count": true, "dot": true, "off": true}
	inboxPrefMsg = "inboxPrefs needs scope (all, priority), priorityKinds (inbox kinds, no repeats), unreadFirst (boolean), groupBy (none, issue, type, day) and badge (count, dot, off)"
)

// validate checks every field and returns the JSON to store.
func (p *InboxPrefs) validate() ([]byte, error) {
	if p.Scope == nil || p.PriorityKinds == nil || p.UnreadFirst == nil || p.GroupBy == nil || p.Badge == nil ||
		!inboxScopes[*p.Scope] || !inboxGroups[*p.GroupBy] || !inboxBadges[*p.Badge] || len(*p.PriorityKinds) > len(InboxKinds) {
		return nil, httpx.Invalid("%s", inboxPrefMsg)
	}
	seen := map[string]bool{}
	for _, k := range *p.PriorityKinds {
		if !InboxKinds[k] || seen[k] {
			return nil, httpx.Invalid("%s", inboxPrefMsg)
		}
		seen[k] = true
	}
	b, err := json.Marshal(p)
	if err != nil {
		return nil, fmt.Errorf("marshal inbox prefs: %w", err)
	}
	return b, nil
}

// inboxPrefsFromStored reads the stored JSON; a value that does not parse or validate is treated as not stored.
func inboxPrefsFromStored(raw []byte) *InboxPrefs {
	if len(raw) == 0 {
		return nil
	}
	var p InboxPrefs
	if json.Unmarshal(raw, &p) != nil {
		return nil
	}
	if _, err := p.validate(); err != nil {
		return nil
	}
	return &p
}

// PreferencesInput is the body of a PUT. At least one field is required; a field left out (or null) is not changed.
type PreferencesInput struct {
	Theme           *string `json:"theme"`
	WhatsNewSeen    *string `json:"whatsNewSeen"`
	HomeView        *string `json:"homeView"`
	FirstDayOfWeek  *int16  `json:"firstDayOfWeek"`
	NameDisplay     *string `json:"nameDisplay"`
	SubmitKey       *string `json:"submitKey"`
	AutoAssignNew   *bool   `json:"autoAssignNew"`
	AutoAssignStart *bool   `json:"autoAssignStart"`
	FontSize        *string `json:"fontSize"`
	UnderlineLinks  *bool   `json:"underlineLinks"`
	PointerCursor   *bool   `json:"pointerCursor"`

	DateFormat       *string `json:"dateFormat"`
	ConvertEmoticons *bool   `json:"convertEmoticons"`
	Density          *string `json:"density"`
	TimeFormat       *string `json:"timeFormat"`
	TimeZone         *string `json:"timeZone"`

	InboxPrefs *InboxPrefs `json:"inboxPrefs"`
}

var (
	whatsNewIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	homeTeamRe   = regexp.MustCompile(`^team:[A-Z][A-Z0-9]{0,9}$`)
	zoneNameRe   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+/-]{0,63}$`)
)

func oneOf(v *string, allowed ...string) bool {
	return v == nil || slices.Contains(allowed, *v)
}

func toPrefs(r dbq.GetUserPreferencesRow) Preferences {
	return Preferences{Theme: r.Theme, WhatsNewSeen: r.WhatsNewSeen, HomeView: r.HomeView, FirstDayOfWeek: int(r.FirstDayOfWeek),
		NameDisplay: r.NameDisplay, SubmitKey: r.SubmitKey, AutoAssignNew: r.AutoAssignNew, AutoAssignStart: r.AutoAssignStart,
		FontSize: r.FontSize, UnderlineLinks: r.UnderlineLinks, PointerCursor: r.PointerCursor,
		ConvertEmoticons: r.ConvertEmoticons, Density: r.Density, DateFormat: r.DateFormat, TimeFormat: r.TimeFormat, TimeZone: r.TimeZone,
		InboxPrefs: inboxPrefsFromStored(r.InboxPrefs)}
}

// defaultPreferences is the answer for a person with no row: today's behaviour.
func defaultPreferences() Preferences {
	return Preferences{Theme: DefaultTheme, HomeView: "issues", NameDisplay: "full", SubmitKey: "mod-enter", FontSize: "default",
		Density: "default", DateFormat: "iso", TimeFormat: "auto", TimeZone: "auto"}
}

// validTimeZone: "auto" or a name the zone database knows (the zone data is embedded, see onboarding.go).
// "Local" and "UTC" style odd names are refused: only names of the Area/City form, or UTC.
func validTimeZone(z string) bool {
	if z == "auto" || z == "UTC" {
		return true
	}
	if !zoneNameRe.MatchString(z) || !strings.Contains(z, "/") {
		return false
	}
	_, err := time.LoadLocation(z)
	return err == nil
}

// GetPreferences returns the caller's preferences; the defaults when none are stored.
func (s *Service) GetPreferences(ctx context.Context, userID uuid.UUID) (Preferences, error) {
	r, err := s.q.GetUserPreferences(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return defaultPreferences(), nil
	}
	if err != nil {
		return Preferences{}, fmt.Errorf("get preferences: %w", err)
	}
	return toPrefs(r), nil
}

// PutPreferences stores the fields given (last write wins) and answers what is stored.
func (s *Service) PutPreferences(ctx context.Context, userID uuid.UUID, in PreferencesInput) (Preferences, error) {
	if in == (PreferencesInput{}) {
		return Preferences{}, httpx.Invalid("at least one preference is required")
	}
	if in.Theme != nil && !themeValues[*in.Theme] {
		return Preferences{}, httpx.Invalid("theme must be linear, paper or terminal")
	}
	if in.WhatsNewSeen != nil && !whatsNewIDRe.MatchString(*in.WhatsNewSeen) {
		return Preferences{}, httpx.Invalid("whatsNewSeen must be an entry id: 1 to 64 of a-z, 0-9, dot, dash, underscore")
	}
	if in.HomeView != nil && !oneOf(in.HomeView, "issues", "my-issues", "inbox", "projects") && !homeTeamRe.MatchString(*in.HomeView) {
		return Preferences{}, httpx.Invalid("homeView must be issues, my-issues, inbox, projects or team:KEY")
	}
	if in.FirstDayOfWeek != nil && *in.FirstDayOfWeek != 0 && *in.FirstDayOfWeek != 1 && *in.FirstDayOfWeek != 6 {
		return Preferences{}, httpx.Invalid("firstDayOfWeek must be 1 (Monday), 0 (Sunday) or 6 (Saturday)")
	}
	if !oneOf(in.NameDisplay, "full", "username") {
		return Preferences{}, httpx.Invalid("nameDisplay must be full or username")
	}
	if !oneOf(in.SubmitKey, "enter", "mod-enter") {
		return Preferences{}, httpx.Invalid("submitKey must be enter or mod-enter")
	}
	if !oneOf(in.FontSize, "small", "default", "large") {
		return Preferences{}, httpx.Invalid("fontSize must be small, default or large")
	}
	if !oneOf(in.Density, "default", "compact") {
		return Preferences{}, httpx.Invalid("density must be default or compact")
	}
	if !oneOf(in.DateFormat, "iso", "dmy", "mdy") {
		return Preferences{}, httpx.Invalid("dateFormat must be iso, dmy or mdy")
	}
	if !oneOf(in.TimeFormat, "auto", "12h", "24h") {
		return Preferences{}, httpx.Invalid("timeFormat must be auto, 12h or 24h")
	}
	if in.TimeZone != nil && !validTimeZone(*in.TimeZone) {
		return Preferences{}, httpx.Invalid("timeZone must be auto, UTC or a zone name such as Europe/London")
	}
	// A digest or quiet window with no stored zone relies on this preference
	// (LAUN-402): "auto" would leave it with no zone and quiet hours would stop.
	if in.TimeZone != nil && *in.TimeZone == "auto" {
		zoneless, err := s.q.HasZonelessSchedule(ctx, userID)
		if err != nil {
			return Preferences{}, fmt.Errorf("check schedules: %w", err)
		}
		if zoneless {
			return Preferences{}, httpx.Invalid("timeZone cannot be auto while a digest or quiet hours has no time zone of its own: choose a zone in the notification settings first")
		}
	}
	var inboxJSON []byte
	if in.InboxPrefs != nil {
		b, err := in.InboxPrefs.validate()
		if err != nil {
			return Preferences{}, err
		}
		inboxJSON = b
	}
	r, err := s.q.PatchUserPreferences(ctx, dbq.PatchUserPreferencesParams{
		UserID: userID, Theme: in.Theme, WhatsNewSeen: in.WhatsNewSeen, HomeView: in.HomeView,
		FirstDayOfWeek: in.FirstDayOfWeek, NameDisplay: in.NameDisplay, SubmitKey: in.SubmitKey,
		AutoAssignNew: in.AutoAssignNew, AutoAssignStart: in.AutoAssignStart, FontSize: in.FontSize,
		UnderlineLinks: in.UnderlineLinks, PointerCursor: in.PointerCursor,
		ConvertEmoticons: in.ConvertEmoticons, Density: in.Density, DateFormat: in.DateFormat,
		TimeFormat: in.TimeFormat, TimeZone: in.TimeZone, InboxPrefs: inboxJSON,
	})
	if err != nil {
		return Preferences{}, fmt.Errorf("put preferences: %w", err)
	}
	return toPrefs(dbq.GetUserPreferencesRow(r)), nil
}
