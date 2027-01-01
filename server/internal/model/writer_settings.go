package model

import (
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// Writer settings are EngineConfig keys on a writer agent (the Article Writer
// or a clone of it). They are how one writer is configured for a website or
// project without code: clone the agent, set these, point a schedule at it.
// Agent packs carry them, so a configuration tested on int is promoted to the
// other rings by export and import.
const (
	// EngineConfigWriterStyle is free-text writing-style instructions: tone,
	// length, what every piece must include.
	EngineConfigWriterStyle = "writer_style"
	// EngineConfigWriterAudience is the default audience.Profile key.
	EngineConfigWriterAudience = "writer_audience"
	// EngineConfigWriterIndustry is the default sector framing.
	EngineConfigWriterIndustry = "writer_industry"
	// EngineConfigWriterFocus is the default focus keywords for a trending run:
	// a list of strings, or one comma-separated string.
	EngineConfigWriterFocus = "writer_focus"
	// EngineConfigWriterDestination names the org's opsapi integration the
	// writer files to — "Workstation Website". A name rather than an ID, so a
	// config exported from one ring finds that ring's own integration (and its
	// own key) on import. Empty is the ring's CMS.
	EngineConfigWriterDestination = "writer_destination"
	// EngineConfigWriterRules is free-text rules every article must keep —
	// what a regulated site may never say ("no investment advice", "never
	// promise a return"). Unlike the style, the self-review checks the draft
	// against them and the revision fixes every break.
	EngineConfigWriterRules = "writer_rules"
	// EngineConfigWriterAuthor is the byline on the website's posts. Empty is
	// the ring's BLOG_AUTHOR_NAME.
	EngineConfigWriterAuthor = "writer_author"
	// EngineConfigWriterCategories is the website categories a post is filed
	// under, by name or slug: a list, or one comma-separated string. They must
	// already exist on the website; the first is the post's primary category.
	EngineConfigWriterCategories = "writer_categories"
	// EngineConfigWriterTags replaces the tags a post gets by default (who it
	// was written for, and its industry) with these: a list, or one
	// comma-separated string. Public sites show tags to readers.
	EngineConfigWriterTags = "writer_tags"
	// EngineConfigWriterCMSImages, when true, uploads a post's cover and the
	// images in its body to the website's own image storage (OpsAPI
	// /api/v2/cms/media), so the site does not load them from this ring.
	EngineConfigWriterCMSImages = "writer_cms_images"
	// EngineConfigWriterCoverStyle is this writer's cover style ("poster",
	// "card", "diagram", "picture"). Empty is the ring's BLOG_COVER_STYLE.
	EngineConfigWriterCoverStyle = "writer_cover_style"
	// EngineConfigWriterPublishLive, when true, files this writer's posts as
	// published instead of as drafts, so a scheduled run puts its article in
	// front of readers with nobody pressing Publish in the CMS. Off unless set:
	// a writer has to be set up for it on purpose, one website at a time.
	EngineConfigWriterPublishLive = "writer_publish_live"
	// EngineConfigWriterInteractive is the first version of writer_blocks: true
	// meant "add a calculator when it helps". A writer without writer_blocks
	// still reads it that way.
	EngineConfigWriterInteractive = "writer_interactive"

	// Interactive blocks (OpsAPI forms in posts). The website's key needs forms
	// read, create and update. A block the brief asks for is built whatever
	// writer_blocks says.

	// EngineConfigWriterBlocks is when the writer adds blocks of its own:
	// BlocksOff, BlocksHelpful or BlocksAlways.
	EngineConfigWriterBlocks = "writer_blocks"
	// EngineConfigWriterBlockKinds is the kinds of block the writer may add on
	// its own (a list); empty is every kind.
	EngineConfigWriterBlockKinds = "writer_block_kinds"
	// EngineConfigWriterLeadFields is the contact details a lead or booking
	// block asks for (LeadFieldName, …); empty is name and email.
	EngineConfigWriterLeadFields = "writer_lead_fields"
	// EngineConfigWriterConsentText is the site's marketing consent wording.
	EngineConfigWriterConsentText = "writer_consent_text"
	// EngineConfigWriterPrivacyURL is the site's privacy notice. A block that
	// collects contact details is only built when it is set.
	EngineConfigWriterPrivacyURL = "writer_privacy_url"
	// EngineConfigWriterRetentionDays is how long a block's responses are
	// kept, in days (DefaultRetentionDays when unset).
	EngineConfigWriterRetentionDays = "writer_retention_days"
	// EngineConfigWriterDisclaimer is the site's disclaimer, added to every
	// block and to the end of every post.
	EngineConfigWriterDisclaimer = "writer_disclaimer"
	// EngineConfigWriterSources are pages research reads first for every
	// article (trusted sources): a list, or one comma-separated string.
	EngineConfigWriterSources = "writer_sources"
)

// When a writer adds interactive blocks of its own (writer_blocks).
const (
	BlocksOff     = "off"
	BlocksHelpful = "helpful"
	BlocksAlways  = "always"
)

// The contact details a lead or booking block may ask for (writer_lead_fields).
const (
	LeadFieldName        = "name"
	LeadFieldEmail       = "email"
	LeadFieldPhone       = "phone"
	LeadFieldAddress     = "address"
	LeadFieldContactTime = "contact_time"
)

// DefaultRetentionDays is how long a block's responses are kept when the
// writer does not say: two years.
const DefaultRetentionDays = 730

// DefaultConsentText is the marketing consent wording when the writer gives
// none.
const DefaultConsentText = "Send me occasional emails with news and offers. I can unsubscribe at any time."

// BlockSettings is how a writer puts interactive blocks in its posts. What
// each block collects, and where it goes, is fixed here and by the pipeline,
// never by the model.
type BlockSettings struct {
	// Mode is BlocksOff, BlocksHelpful or BlocksAlways.
	Mode string `json:"mode,omitempty"`
	// Kinds limits the blocks the writer adds on its own; empty is every kind.
	Kinds []string `json:"kinds,omitempty"`
	// LeadFields are the contact details a lead or booking block asks for.
	LeadFields    []string `json:"lead_fields,omitempty"`
	ConsentText   string   `json:"consent_text,omitempty"`
	PrivacyURL    string   `json:"privacy_url,omitempty"`
	RetentionDays int      `json:"retention_days,omitempty"`
	Disclaimer    string   `json:"disclaimer,omitempty"`
}

// WriterSettings is a writer agent's configuration, read from EngineConfig.
type WriterSettings struct {
	Style       string
	Audience    string
	Industry    string
	Focus       []string
	Destination string
	Rules       string
	// Blocks is how the writer puts interactive blocks in its posts.
	Blocks BlockSettings
	// Sources are pages research reads first for every article.
	Sources []string
	// Post is how the writer's articles are filed on its website.
	Post PostSettings
}

// PostSettings is how a writer files posts on its website. The zero value
// files them as every writer did before these settings existed.
type PostSettings struct {
	Author     string   `json:"author,omitempty"`
	Categories []string `json:"categories,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	CMSImages  bool     `json:"cms_images,omitempty"`
	// CoverStyle is what the writer's covers are; empty is the ring's style.
	CoverStyle string `json:"cover_style,omitempty"`
	// Live files the post as published rather than as a draft.
	Live bool `json:"live,omitempty"`
}

// WriterSettingsOf reads a writer agent's settings. A nil agent, or one never
// configured, has none — and runs exactly as before.
func WriterSettingsOf(a *Agent) WriterSettings {
	if a == nil || a.EngineConfig == nil {
		return WriterSettings{}
	}
	str := func(k string) string {
		v, _ := a.EngineConfig[k].(string)
		return strings.TrimSpace(v)
	}
	return WriterSettings{
		Style:       str(EngineConfigWriterStyle),
		Audience:    str(EngineConfigWriterAudience),
		Industry:    str(EngineConfigWriterIndustry),
		Focus:       stringList(a.EngineConfig[EngineConfigWriterFocus]),
		Destination: str(EngineConfigWriterDestination),
		Rules:       str(EngineConfigWriterRules),
		Blocks: BlockSettings{
			Mode:          blocksMode(str(EngineConfigWriterBlocks), boolSetting(a.EngineConfig[EngineConfigWriterInteractive])),
			Kinds:         stringList(a.EngineConfig[EngineConfigWriterBlockKinds]),
			LeadFields:    stringList(a.EngineConfig[EngineConfigWriterLeadFields]),
			ConsentText:   str(EngineConfigWriterConsentText),
			PrivacyURL:    str(EngineConfigWriterPrivacyURL),
			RetentionDays: retentionDays(a.EngineConfig[EngineConfigWriterRetentionDays]),
			Disclaimer:    str(EngineConfigWriterDisclaimer),
		},
		Sources: stringList(a.EngineConfig[EngineConfigWriterSources]),
		Post: PostSettings{
			Author:     str(EngineConfigWriterAuthor),
			Categories: stringList(a.EngineConfig[EngineConfigWriterCategories]),
			Tags:       stringList(a.EngineConfig[EngineConfigWriterTags]),
			CMSImages:  boolSetting(a.EngineConfig[EngineConfigWriterCMSImages]),
			CoverStyle: strings.ToLower(str(EngineConfigWriterCoverStyle)),
			Live:       boolSetting(a.EngineConfig[EngineConfigWriterPublishLive]),
		},
	}
}

// blocksMode is writer_blocks, or for a writer saved before it existed what
// writer_interactive meant: a calculator when it helps.
func blocksMode(mode string, interactive bool) string {
	switch mode = strings.ToLower(mode); mode {
	case BlocksOff, BlocksHelpful, BlocksAlways:
		return mode
	}
	if interactive {
		return BlocksHelpful
	}
	return BlocksOff
}

// retentionDays reads writer_retention_days (a number, or a number a form
// saved as text), kept within what OpsAPI takes (1 to 3650); anything else
// is DefaultRetentionDays.
func retentionDays(v any) int {
	var n float64
	switch t := v.(type) {
	case float64:
		n = t
	case int:
		n = float64(t)
	case string:
		_, _ = fmt.Sscan(strings.TrimSpace(t), &n)
	}
	if n < 1 || n > 3650 {
		return DefaultRetentionDays
	}
	return int(n)
}

// boolSetting reads a JSON boolean, or the strings "true"/"false" a form or
// an older pack may have saved.
func boolSetting(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return strings.EqualFold(strings.TrimSpace(t), "true")
	}
	return false
}

// ApplyWriterSettings fills what the request left unset from the agent's
// settings. What a launch or schedule names itself always wins, so one agent
// can serve several schedules with different keywords.
func (r *GenerateBlogRequest) ApplyWriterSettings(ws WriterSettings) {
	if r.Style == "" {
		r.Style = ws.Style
	}
	if r.Rules == "" {
		r.Rules = ws.Rules
	}
	if r.Audience == "" {
		r.Audience = ws.Audience
	}
	if r.Industry == "" {
		r.Industry = ws.Industry
	}
	if r.Destination == "" {
		r.Destination = ws.Destination
	}
	if r.Trending && len(r.Focus) == 0 && len(ws.Focus) > 0 {
		r.Focus = append([]string(nil), ws.Focus...)
	}
}

// stringList reads a JSON list of strings, or a comma-separated string, as
// trimmed non-empty strings.
func stringList(v any) []string {
	var raw []string
	switch t := v.(type) {
	case []string:
		raw = t
	case []any:
		for _, x := range t {
			if s, ok := x.(string); ok {
				raw = append(raw, s)
			}
		}
	case string:
		raw = strings.Split(t, ",")
	}
	var out []string
	for _, s := range raw {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// BlogDestination is a website a writer can file to, as the UI sees it: never
// the key, only whether one is configured.
type BlogDestination struct {
	Name      string `json:"name"`
	BaseURL   string `json:"base_url"`
	Namespace string `json:"namespace"`
	// Ready is false when the integration is missing its key, namespace or a
	// valid URL, or is not active — filing to it would fail.
	Ready bool `json:"ready"`
}

// WebsiteForm is one of a website's own forms a brief may put in its article
// ("Use an existing form"): a published form, or a template the article gets
// a copy of.
type WebsiteForm struct {
	UUID     string `json:"uuid"`
	Title    string `json:"title"`
	Kind     string `json:"kind,omitempty"`
	Status   string `json:"status"`
	Template bool   `json:"template"`
}

// WebsiteCheck answers the add-website form's first question: is this
// namespace (on this OpsAPI) already a saved website of the org? It never
// carries a key — Ready only says whether the stored one is usable.
type WebsiteCheck struct {
	Namespace string `json:"namespace"`
	BaseURL   string `json:"base_url"`
	Exists    bool   `json:"exists"`
	// Name, IntegrationID and Ready describe the saved website when Exists.
	Name          string     `json:"name,omitempty"`
	IntegrationID *uuid.UUID `json:"integration_id,omitempty"`
	Ready         bool       `json:"ready"`
	// Ring is the ring's own CMS namespace: it exists, with the ring's
	// configured key, without being saved as a website.
	Ring bool `json:"ring,omitempty"`
}
