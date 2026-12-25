package discord

import (
	"encoding/json"
	"testing"
	"time"
)

func TestOptional(t *testing.T) {
	type params struct {
		A Optional[string] `json:"a,omitzero"`
		B Optional[string] `json:"b,omitzero"`
		C Optional[int]    `json:"c,omitzero"`
	}

	got, err := json.Marshal(params{B: Null[string](), C: Some(0)})
	if err != nil || string(got) != `{"b":null,"c":0}` {
		t.Errorf("marshal = %s, %v", got, err)
	}

	var back params
	if err := json.Unmarshal([]byte(`{"a":"x","b":null}`), &back); err != nil {
		t.Fatal(err)
	}
	if v, ok := back.A.Get(); !ok || v != "x" || !back.B.IsNull() || !back.C.IsZero() {
		t.Errorf("unmarshal = %+v", back)
	}
}

func TestGuildMembersRequestEncoding(t *testing.T) {
	for want, req := range map[string]GuildMembersRequest{
		`{"guild_id":"g","limit":0,"query":""}`:                   {GuildID: "g"},
		`{"guild_id":"g","limit":5,"presences":true,"query":"a"}`: {GuildID: "g", Query: "a", Limit: 5, Presences: true},
		`{"guild_id":"g","nonce":"n","user_ids":["1"]}`:           {GuildID: "g", UserIDs: []string{"1"}, Limit: 5, Nonce: "n"},
	} {
		if got, err := json.Marshal(req); err != nil || string(got) != want {
			t.Errorf("got %s, %v; want %s", got, err, want)
		}
	}
}

func TestSnowflakeTime(t *testing.T) {
	// The example from Discord's documentation.
	want := time.UnixMilli(1462015105796)
	if got := SnowflakeTime("175928847299117063"); !got.Equal(want) {
		t.Errorf("SnowflakeTime = %v, want %v", got, want)
	}
	if !SnowflakeTime("nope").IsZero() {
		t.Error("an invalid ID must give the zero time")
	}
}

func TestMentionsAndURLs(t *testing.T) {
	u := &User{ID: "175928847299117063", Username: "name", Avatar: "a_hash"}
	if u.Mention() != "<@175928847299117063>" || u.DisplayName() != "name" {
		t.Errorf("user = %s %s", u.Mention(), u.DisplayName())
	}
	if got := u.AvatarURL(64); got != CDN+"/avatars/175928847299117063/a_hash.webp?animated=true&size=64" {
		t.Errorf("animated avatar = %s", got)
	}

	u.Avatar = ""
	if got := u.AvatarURL(0); got != CDN+"/embed/avatars/2.png" { // (id >> 22) % 6
		t.Errorf("default avatar = %s", got)
	}
	u.Discriminator = "0008"
	if got := u.AvatarURL(0); got != CDN+"/embed/avatars/3.png" {
		t.Errorf("legacy default avatar = %s", got)
	}

	m := &Member{User: u, Nick: "nick", Avatar: "hash"}
	if m.DisplayName() != "nick" || m.AvatarURL("g", 0) != CDN+"/guilds/g/users/175928847299117063/avatars/hash.png" {
		t.Errorf("member = %s %s", m.DisplayName(), m.AvatarURL("g", 0))
	}

	custom := &Emoji{ID: "1", Name: "wave", Animated: true}
	if custom.APIName() != "wave:1" || custom.MessageFormat() != "<a:wave:1>" || custom.URL(0) != CDN+"/emojis/1.webp?animated=true" {
		t.Errorf("emoji = %s %s %s", custom.APIName(), custom.MessageFormat(), custom.URL(0))
	}
	if unicode := (&Emoji{Name: "👍"}); unicode.APIName() != "👍" || unicode.MessageFormat() != "👍" || unicode.URL(0) != "" {
		t.Error("a Unicode emoji is its own name")
	}

	if got := (&Guild{ID: "g"}).IconURL(0); got != "" {
		t.Errorf("icon of a guild without one = %q", got)
	}
	if got := (&Message{ID: "m", ChannelID: "c"}).URL(); got != "https://discord.com/channels/@me/c/m" {
		t.Errorf("message URL = %s", got)
	}
	if got := Timestamp(time.Unix(1618953630, 0), TimestampRelative); got != "<t:1618953630:R>" {
		t.Errorf("timestamp = %s", got)
	}
	if got := ImageData("image/png", []byte("hi")); got != "data:image/png;base64,aGk=" {
		t.Errorf("image data = %s", got)
	}
}

func TestImageURLs(t *testing.T) {
	u := &User{ID: "u", Banner: "ub"}
	guild := &Guild{ID: "g", Splash: "s", DiscoverySplash: "d"}
	app := &Application{ID: "a", Icon: "i", CoverImage: "c"}
	for want, got := range map[string]string{
		"/guilds/g/users/u/banners/a_mb.webp?animated=true": (&Member{User: u, Banner: "a_mb"}).BannerURL("g", 0),
		"/banners/u/ub.png":                                   (&Member{User: u}).BannerURL("g", 0),
		"/avatar-decoration-presets/a_deco.png?size=64":       (&AvatarDecoration{Asset: "a_deco"}).URL(64), // an animated PNG
		"/guild-tag-badges/g/b.png":                           (&UserPrimaryGuild{GuildID: "g", Badge: "b"}).BadgeURL(0),
		"/role-icons/r/i.png":                                 (&Role{ID: "r", Icon: "i"}).IconURL(0),
		"/splashes/g/s.png":                                   guild.SplashURL(0),
		"/discovery-splashes/g/d.png":                         guild.DiscoverySplashURL(0),
		"/guild-events/e/i.png":                               (&GuildScheduledEvent{ID: "e", Image: "i"}).ImageURL(0),
		"/app-icons/a/i.png":                                  app.IconURL(0),
		"/app-icons/a/c.png":                                  app.CoverImageURL(0),
		"/team-icons/t/i.png":                                 (&Team{ID: "t", Icon: "i"}).IconURL(0),
		"/stickers/1.png":                                     (&Sticker{ID: "1", FormatType: StickerFormatAPNG}).URL(),
		"/stickers/2.json":                                    (&StickerItem{ID: "2", FormatType: StickerFormatLottie}).URL(),
		"/app-assets/710982414301790216/store/b.png?size=128": (&StickerPack{BannerAssetID: "b"}).BannerURL(128),
		"/soundboard-sounds/1":                                (&SoundboardSound{SoundID: "1"}).URL(),
	} {
		if got != CDN+want {
			t.Errorf("got %s, want %s", got, CDN+want)
		}
	}

	if got := (&Sticker{ID: "3", FormatType: StickerFormatGIF}).URL(); got != "https://media.discordapp.net/stickers/3.gif" {
		t.Errorf("GIF sticker = %s", got)
	}
	if got := GuildWidgetImageURL("g", "banner2"); got != "https://discord.com/api/guilds/g/widget.png?style=banner2" {
		t.Errorf("widget = %s", got)
	}
	if (&Role{ID: "r"}).IconURL(64) != "" || (&Guild{ID: "g"}).SplashURL(0) != "" || (&Member{}).BannerURL("g", 0) != "" {
		t.Error("an image that is not set has a URL")
	}
}

func TestRecurrenceRule(t *testing.T) {
	start := time.Date(2026, 7, 24, 18, 0, 0, 0, time.UTC)
	got, err := json.Marshal([]GuildScheduledEventParams{
		{RecurrenceRule: Some(GuildScheduledEventRecurrenceRule{
			Start: start, Frequency: RecurrenceYearly, Interval: 1, ByMonth: []time.Month{time.July}, ByMonthDay: []int{24},
		})},
		{RecurrenceRule: Some(GuildScheduledEventRecurrenceRule{
			Start: start, Frequency: RecurrenceMonthly, Interval: 1, ByNWeekday: []RecurrenceNWeekday{{N: 4, Day: RecurrenceMonday}},
		})},
		{RecurrenceRule: Null[GuildScheduledEventRecurrenceRule]()},
		{},
	})
	if err != nil {
		t.Fatal(err)
	}
	assertJSONEqual(t, got, `[
		{"recurrence_rule":{"start":"2026-07-24T18:00:00Z","frequency":0,"interval":1,"by_month":[7],"by_month_day":[24]}},
		{"recurrence_rule":{"start":"2026-07-24T18:00:00Z","frequency":1,"interval":1,"by_n_weekday":[{"n":4,"day":0}]}},
		{"recurrence_rule":null},
		{}
	]`)

	// As received, with the fields that do not apply sent as null.
	var e GuildScheduledEvent
	if err := json.Unmarshal([]byte(`{"id":"e","recurrence_rule":{"start":"2026-07-24T18:00:00+00:00","end":null,"frequency":2,"interval":2,
		"by_weekday":[2],"by_n_weekday":null,"by_month":null,"by_month_day":null,"by_year_day":null,"count":null}}`), &e); err != nil {
		t.Fatal(err)
	}
	if r := e.RecurrenceRule; !r.Start.Equal(start) || r.Frequency != RecurrenceWeekly || r.Interval != 2 || len(r.ByWeekday) != 1 || r.ByWeekday[0] != RecurrenceWednesday || r.End != nil {
		t.Errorf("rule = %+v", r)
	}
}

func TestDecodeNewerFields(t *testing.T) {
	var app Application
	if err := json.Unmarshal([]byte(`{"id":"a","flags":64,"flags_new":"4294967360","event_webhooks_status":2,"event_webhooks_types":["ENTITLEMENT_CREATE"],
		"team":{"id":"t","name":"Team","owner_user_id":"1","members":[{"membership_state":2,"team_id":"t","role":"admin","user":{"id":"2"}}]}}`), &app); err != nil {
		t.Fatal(err)
	}
	if app.FlagsNew != 1<<32|ApplicationFlagAutoModerationRuleCreateBadge || app.EventWebhooksStatus != EventWebhooksEnabled ||
		app.Team.OwnerUserID != "1" || app.Team.Members[0].User.ID != "2" || app.Team.Members[0].MembershipState != TeamMembershipAccepted {
		t.Errorf("application = %+v, team %+v", app, app.Team)
	}

	var m MessageCreate
	if err := json.Unmarshal([]byte(`{"id":"m","channel_type":5,"type":7,"actor":{"id":"9"},
		"mentions":[{"id":"1","member":{"nick":"Ann"},"collectibles":{"nameplate":{"palette":"cobalt"}}}],
		"attachments":[{"id":"1","flags":24,"placeholder":"x"}],
		"embeds":[{"type":"components","flags":16,"components":[{"type":17,"components":[{"type":10,"content":"hi"}]}]},{"type":"audio","audio":{"url":"u"}}],
		"shared_client_theme":{"colors":["5865F2"],"gradient_angle":0,"base_mix":58,"base_theme":1},
		"role_subscription_data":{"tier_name":"Gold","total_months_subscribed":3},
		"resolved":{"users":{"1":{"id":"1"}}}}`), &m); err != nil {
		t.Fatal(err)
	}
	if *m.ChannelType != ChannelTypeGuildNews || m.Actor.ID != "9" || m.Mentions[0].Member.Nick != "Ann" || m.Mentions[0].Collectibles.Nameplate.Palette != "cobalt" ||
		m.Attachments[0].Flags != AttachmentFlagIsSpoiler|AttachmentFlagContainsExplicitContent || m.Embeds[0].Flags != EmbedFlagContainsExplicitContent ||
		m.Embeds[1].Audio.URL != "u" || m.SharedClientTheme.BaseTheme != BaseThemeDark || m.RoleSubscriptionData.TotalMonthsSubscribed != 3 || m.Resolved.Users["1"] == nil {
		t.Errorf("message = %+v", m.Message)
	}
	if text, ok := m.Embeds[0].Components[0].(*Container).Components[0].(*TextDisplay); !ok || text.Content != "hi" {
		t.Errorf("embed components = %+v", m.Embeds[0].Components)
	}

	var p Presence
	if err := json.Unmarshal([]byte(`{"client_status":{"vr":"online"},"activities":[{"name":"Game","status_display_type":null,"details_url":null,
		"party":{"id":"p","size":[2,5]},"assets":{"large_image":"mp:x"},"secrets":{"join":"s"},"flags":3,"buttons":["Play"]},{"name":"Other","status_display_type":2}]}`), &p); err != nil {
		t.Fatal(err)
	}
	a := p.Activities[0]
	if p.ClientStatus.VR != StatusOnline || a.Party.Size[1] != 5 || a.Assets.LargeImage != "mp:x" || a.Secrets.Join != "s" || a.Buttons[0] != "Play" ||
		a.Flags != ActivityFlagInstance|ActivityFlagJoin || p.Activities[1].StatusDisplayType != StatusDisplayDetails {
		t.Errorf("presence = %+v, activity %+v", p, a)
	}
}

// Discord does not validate the fields of an activity, so an odd one must not
// lose the event it is in.
func TestDecodeActivityWithWrongTypes(t *testing.T) {
	var g GuildCreate
	if err := json.Unmarshal([]byte(`{"id":"g","presences":[
		{"user":{"id":"1"},"status":"online","activities":[
			{"name":"Odd","type":"0","created_at":"now","flags":1.5,"instance":1,"party":{"id":7,"size":["1","5"]},"assets":[],"secrets":"s",
				"buttons":[{"label":"Play"}],"emoji":{"id":5},"timestamps":{"start":"x"},"state":"in a match"},
			"nonsense",{"name":"Fine"}]},
		{"user":{"id":"2"},"status":"idle","activities":[]}]}`), &g); err != nil {
		t.Fatal(err)
	}
	if g.ID != "g" || len(g.Presences) != 2 || g.Presences[1].Status != StatusIdle {
		t.Fatalf("guild = %+v", g.Guild)
	}
	if a := g.Presences[0].Activities; len(a) != 3 || a[0].Name != "Odd" || a[0].State != "in a match" || a[0].Flags != 0 || a[2].Name != "Fine" {
		t.Errorf("activities = %+v", a)
	}

	var a Activity
	if err := json.Unmarshal([]byte(`{"name":`), &a); err == nil {
		t.Error("invalid JSON was accepted")
	}
}

func TestMemberPermissions(t *testing.T) {
	guild := &Guild{ID: "g", OwnerID: "owner", Roles: []*Role{
		{ID: "g", Permissions: PermissionViewChannel | PermissionSendMessages},
		{ID: "mod", Permissions: PermissionManageMessages},
		{ID: "admin", Permissions: PermissionAdministrator},
	}}
	channel := &Channel{PermissionOverwrites: []*PermissionOverwrite{
		{ID: "u", Type: PermissionOverwriteMember, Allow: PermissionAttachFiles | PermissionAddReactions},
		{ID: "hidden", Type: PermissionOverwriteMember, Deny: PermissionViewChannel},
		{ID: "mod", Type: PermissionOverwriteRole, Allow: PermissionSendMessages},
		{ID: "g", Type: PermissionOverwriteRole, Deny: PermissionSendMessages},
		{ID: "other", Type: PermissionOverwriteRole, Allow: PermissionBanMembers},
	}}

	// A forum post: members cannot start posts but can reply in them.
	thread := &Channel{Type: ChannelTypeGuildPublicThread, PermissionOverwrites: []*PermissionOverwrite{
		{ID: "u", Type: PermissionOverwriteMember, Allow: PermissionAttachFiles},
		{ID: "g", Type: PermissionOverwriteRole, Deny: PermissionSendMessages, Allow: PermissionSendMessagesInThreads},
	}}

	member := func(id string, roles ...string) *Member { return &Member{User: &User{ID: id}, Roles: roles} }
	timedOut := func(m *Member) *Member {
		until := time.Now().Add(time.Hour)
		m.TimeoutEnds = &until
		return m
	}
	expired := member("x", "mod")
	past := time.Now().Add(-time.Hour)
	expired.TimeoutEnds = &past

	tests := []struct {
		name    string
		channel *Channel
		member  *Member
		want    int64
	}{
		{"guild-wide", nil, member("u"), PermissionViewChannel | PermissionSendMessages},
		{"everyone is denied; files go with sending", channel, member("u"), PermissionViewChannel | PermissionAddReactions},
		{"nothing without seeing the channel", channel, member("hidden", "mod"), 0},
		{"a timeout leaves viewing", channel, timedOut(member("x", "mod")), PermissionViewChannel},
		{"in the guild too", nil, timedOut(member("x", "mod")), PermissionViewChannel},
		{"but not for administrators", channel, timedOut(member("x", "admin")), PermissionAll},
		{"a timeout that is over does nothing", nil, expired,
			PermissionViewChannel | PermissionSendMessages | PermissionManageMessages},
		{"a role overrides the denial of everyone", channel, member("x", "mod"),
			PermissionViewChannel | PermissionSendMessages | PermissionManageMessages},
		{"administrators skip overwrites", channel, member("x", "admin"), PermissionAll},
		{"so does the owner", channel, member("owner"), PermissionAll},
		{"files go with sending in threads in a thread", thread, member("u"),
			PermissionViewChannel | PermissionSendMessagesInThreads | PermissionAttachFiles},
	}
	for _, tt := range tests {
		if got := MemberPermissions(guild, tt.channel, tt.member); got != tt.want {
			t.Errorf("%s: got %b, want %b", tt.name, got, tt.want)
		}
	}
}

func TestRoleTagsDecodeNullAsPresent(t *testing.T) {
	var role Role
	if err := json.Unmarshal([]byte(`{"id":"r","tags":{"bot_id":"b","guild_connections":null}}`), &role); err != nil {
		t.Fatal(err)
	}
	if role.Tags.BotID != "b" || !role.Tags.GuildConnections || role.Tags.PremiumSubscriber {
		t.Errorf("tags = %+v", role.Tags)
	}
}
