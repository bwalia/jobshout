package handler

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"

	"github.com/jobshout/server/internal/middleware"
	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/service"
	"github.com/jobshout/server/internal/usage"
)

// AuthHandler handles authentication HTTP endpoints.
type AuthHandler struct {
	authSvc         service.AuthService
	validate        *validator.Validate
	frontendBaseURL string
}

// NewAuthHandler creates a new AuthHandler.
func NewAuthHandler(authSvc service.AuthService, frontendBaseURL string) *AuthHandler {
	return &AuthHandler{
		authSvc:         authSvc,
		validate:        validator.New(),
		frontendBaseURL: strings.TrimRight(frontendBaseURL, "/"),
	}
}

// Register handles POST /auth/register
func (h *AuthHandler) Register(w http.ResponseWriter, r *http.Request) {
	var req model.RegisterRequest
	if !DecodeJSON(w, r, &req) {
		return
	}

	if err := h.validate.Struct(req); err != nil {
		RespondError(w, http.StatusBadRequest, validationMessage(err))
		return
	}

	resp, err := h.authSvc.Register(r.Context(), req)
	trackSignIn(r, "signup", "password", resp, err)
	if err != nil {
		if errors.Is(err, service.ErrEmailAlreadyExists) {
			RespondError(w, http.StatusConflict,
				"An account with this email already exists. Sign in instead (if you signed up with Google, use “Continue with Google”), or use a different email to create a new account.")
			return
		}
		RespondError(w, http.StatusInternalServerError,
			"We couldn't create your account because of a problem on our side. Please wait a few minutes and try again. If it keeps happening, contact the JobShout team with the email you used and roughly when you tried.")
		return
	}

	RespondJSON(w, http.StatusCreated, resp)
}

// Login handles POST /auth/login
func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	var req model.LoginRequest
	if !DecodeJSON(w, r, &req) {
		return
	}

	if err := h.validate.Struct(req); err != nil {
		RespondError(w, http.StatusBadRequest, validationMessage(err))
		return
	}

	resp, err := h.authSvc.Login(r.Context(), req)
	trackSignIn(r, "login", "password", resp, err)
	if err != nil {
		if errors.Is(err, service.ErrInvalidCredentials) {
			RespondError(w, http.StatusUnauthorized,
				"That email and password don't match. Check for typos and that Caps Lock is off. If you signed up with Google, use “Continue with Google”. No account yet? Sign up instead.")
			return
		}
		RespondError(w, http.StatusInternalServerError, "login failed")
		return
	}

	RespondJSON(w, http.StatusOK, resp)
}

// Refresh handles POST /auth/refresh
func (h *AuthHandler) Refresh(w http.ResponseWriter, r *http.Request) {
	var req model.RefreshRequest
	if !DecodeJSON(w, r, &req) {
		return
	}

	if err := h.validate.Struct(req); err != nil {
		RespondError(w, http.StatusBadRequest, "validation failed: "+err.Error())
		return
	}

	resp, err := h.authSvc.RefreshToken(r.Context(), req.RefreshToken)
	if err != nil {
		if errors.Is(err, service.ErrInvalidRefreshToken) || errors.Is(err, service.ErrRefreshTokenExpired) {
			RespondError(w, http.StatusUnauthorized, err.Error())
			return
		}
		RespondError(w, http.StatusInternalServerError, "token refresh failed")
		return
	}

	RespondJSON(w, http.StatusOK, resp)
}

// GetMe handles GET /auth/me
func (h *AuthHandler) GetMe(w http.ResponseWriter, r *http.Request) {
	userIDStr := middleware.GetUserID(r.Context())
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		RespondError(w, http.StatusUnauthorized, "invalid user ID in token")
		return
	}

	user, err := h.authSvc.GetMe(r.Context(), userID)
	if err != nil {
		if errors.Is(err, service.ErrUserNotFound) {
			RespondError(w, http.StatusNotFound, err.Error())
			return
		}
		RespondError(w, http.StatusInternalServerError, "failed to get user")
		return
	}

	RespondJSON(w, http.StatusOK, user)
}

// UpdateProfile handles PATCH /auth/me
func (h *AuthHandler) UpdateProfile(w http.ResponseWriter, r *http.Request) {
	userIDStr := middleware.GetUserID(r.Context())
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		RespondError(w, http.StatusUnauthorized, "invalid user ID in token")
		return
	}

	var req model.UpdateProfileRequest
	if !DecodeJSON(w, r, &req) {
		return
	}

	user, err := h.authSvc.UpdateProfile(r.Context(), userID, req)
	if err != nil {
		if errors.Is(err, service.ErrUserNotFound) {
			RespondError(w, http.StatusNotFound, err.Error())
			return
		}
		RespondError(w, http.StatusInternalServerError, "failed to update profile")
		return
	}

	RespondJSON(w, http.StatusOK, user)
}

// GoogleStatus handles GET /auth/google/status
func (h *AuthHandler) GoogleStatus(w http.ResponseWriter, r *http.Request) {
	RespondJSON(w, http.StatusOK, map[string]bool{"enabled": h.authSvc.GoogleEnabled()})
}

// GoogleStart handles GET /auth/google/start — the browser is sent to Google.
// Pass native=1 so the final redirect uses jobshout:// for native apps.
func (h *AuthHandler) GoogleStart(w http.ResponseWriter, r *http.Request) {
	intent := r.URL.Query().Get("intent")
	orgName := r.URL.Query().Get("org_name")
	native := r.URL.Query().Get("native") == "1" || strings.EqualFold(r.URL.Query().Get("native"), "true")
	authURL, err := h.authSvc.StartGoogle(r.Context(), intent, orgName, native)
	if err != nil {
		h.redirectGoogleError(w, r, intent, native, googleErrorCode(err))
		return
	}
	http.Redirect(w, r, authURL, http.StatusFound)
}

// GoogleCallback handles GET /auth/google/callback — Google redirects here.
func (h *AuthHandler) GoogleCallback(w http.ResponseWriter, r *http.Request) {
	state := r.URL.Query().Get("state")
	if errParam := r.URL.Query().Get("error"); errParam != "" {
		code := "denied"
		if errParam != "access_denied" {
			code = "failed"
		}
		intent, native := h.authSvc.AbandonGoogle(r.Context(), state)
		h.redirectGoogleError(w, r, intent, native, code)
		return
	}
	code := r.URL.Query().Get("code")
	if state == "" || code == "" {
		intent, native := h.authSvc.AbandonGoogle(r.Context(), state)
		h.redirectGoogleError(w, r, intent, native, "missing_code")
		return
	}
	ticket, gotIntent, native, err := h.authSvc.CompleteGoogle(r.Context(), state, code)
	if err != nil {
		h.redirectGoogleError(w, r, gotIntent, native, googleErrorCode(err))
		return
	}
	dest := h.frontendBaseURL + "/auth/google/callback?ticket=" + url.QueryEscape(ticket)
	if native {
		dest = service.NativeGoogleCallbackURL(ticket)
	}
	http.Redirect(w, r, dest, http.StatusFound)
}

// GoogleComplete handles POST /auth/google/complete
func (h *AuthHandler) GoogleComplete(w http.ResponseWriter, r *http.Request) {
	var req model.GoogleCompleteRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	if err := h.validate.Struct(req); err != nil {
		RespondError(w, http.StatusBadRequest, "validation failed: "+err.Error())
		return
	}
	resp, err := h.authSvc.ExchangeGoogleTicket(r.Context(), req.Ticket, req.Device)
	trackSignIn(r, "login", "google", resp, err)
	if err != nil {
		if errors.Is(err, service.ErrInvalidGoogleTicket) || errors.Is(err, service.ErrUserNotFound) {
			RespondError(w, http.StatusUnauthorized, err.Error())
			return
		}
		RespondError(w, http.StatusInternalServerError, "google sign-in failed")
		return
	}
	RespondJSON(w, http.StatusOK, resp)
}

func (h *AuthHandler) redirectGoogleError(w http.ResponseWriter, r *http.Request, intent string, native bool, code string) {
	if native {
		http.Redirect(w, r, service.NativeGoogleErrorURL(code), http.StatusFound)
		return
	}
	path := "/login"
	if intent == "signup" {
		path = "/signup"
	}
	dest := h.frontendBaseURL + path + "?error=" + url.QueryEscape(code)
	http.Redirect(w, r, dest, http.StatusFound)
}

func googleErrorCode(err error) string {
	switch {
	case errors.Is(err, service.ErrGoogleAuthNotConfigured):
		return "not_configured"
	case errors.Is(err, service.ErrInvalidGoogleState):
		return "invalid_state"
	case errors.Is(err, service.ErrGoogleEmailNotVerified):
		return "unverified_email"
	default:
		return "failed"
	}
}

// fieldLabels names request fields the way the forms label them.
var fieldLabels = map[string]string{
	"Email":    "Email",
	"Password": "Password",
	"FullName": "Full name",
	"OrgName":  "Organization name",
}

// fieldHints tells the person what to do about a field, after saying what is
// wrong with it.
var fieldHints = map[string]string{
	"Email":    "Use the address you check, like name@company.com.",
	"Password": "A short phrase of a few words is long enough and easy to remember.",
	"FullName": "Enter your first and last name.",
	"OrgName":  "Your company or team name works well.",
}

// validationMessage turns validator output, which names Go struct fields and
// tags, into sentences a person filling in the form can act on.
func validationMessage(err error) string {
	var fieldErrs validator.ValidationErrors
	if !errors.As(err, &fieldErrs) || len(fieldErrs) == 0 {
		return "Some of the details you entered aren't valid. Please check each field and try again."
	}
	msgs := make([]string, 0, len(fieldErrs))
	for _, fe := range fieldErrs {
		field := fe.Field()
		label := fieldLabels[field]
		if label == "" {
			label = field
		}
		var msg string
		switch fe.Tag() {
		case "required":
			msg = label + " is required."
		case "email":
			msg = "That email address doesn't look right. Check for typos or extra spaces."
		case "min":
			msg = label + " must be at least " + fe.Param() + " characters."
		case "max":
			msg = label + " must be at most " + fe.Param() + " characters."
		default:
			msg = label + " is not valid."
		}
		if hint := fieldHints[field]; hint != "" {
			msg += " " + hint
		}
		msgs = append(msgs, msg)
	}
	return strings.Join(msgs, " ")
}

// trackSignIn records a sign-in or sign-up for the Usage dashboard. A failed
// attempt names no user (none is known), so only platform admins see it.
func trackSignIn(r *http.Request, action, method string, resp *model.AuthResponse, err error) {
	ev := usage.Event{
		Feature:  usage.FeatureAccount,
		Action:   action,
		Status:   usage.StatusSuccess,
		Source:   usage.SourceWeb,
		Metadata: map[string]any{"method": method},
	}
	if err != nil {
		ev.Action, ev.Status = action+"_failed", usage.StatusFailed
		ev.Error = "sign-in was refused"
	} else if resp != nil {
		id := resp.User.ID
		ev.UserID, ev.OrgID = &id, resp.User.OrgID
	}
	usage.Track(context.WithoutCancel(r.Context()), ev)
}

// SignInProviders handles GET /auth/providers — which "Continue with …"
// buttons the web should show, in one public probe.
func (h *AuthHandler) SignInProviders(w http.ResponseWriter, r *http.Request) {
	RespondJSON(w, http.StatusOK, h.authSvc.SignInProviders())
}

// SocialStatus handles GET /auth/{provider}/status.
func (h *AuthHandler) SocialStatus(provider string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		RespondJSON(w, http.StatusOK, map[string]bool{"enabled": h.authSvc.SocialEnabled(provider)})
	}
}

// SocialStart handles GET /auth/{provider}/start — the browser is sent to the
// provider's consent page. Web only: there is no native (jobshout://) return.
func (h *AuthHandler) SocialStart(provider string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		intent := r.URL.Query().Get("intent")
		authURL, err := h.authSvc.StartSocial(r.Context(), provider, intent, r.URL.Query().Get("org_name"))
		if err != nil {
			h.redirectSocialError(w, r, provider, intent, socialErrorCode(err))
			return
		}
		http.Redirect(w, r, authURL, http.StatusFound)
	}
}

// SocialCallback handles GET /auth/{provider}/callback — the provider
// redirects here with ?code=&state= (or ?error=).
func (h *AuthHandler) SocialCallback(provider string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		state := q.Get("state")
		if errParam := q.Get("error"); errParam != "" {
			code := "failed"
			// LinkedIn says user_cancelled_login / user_cancelled_authorize;
			// standard OAuth says access_denied.
			if errParam == "access_denied" || strings.HasPrefix(errParam, "user_cancelled") {
				code = "denied"
			}
			h.redirectSocialError(w, r, provider, h.authSvc.AbandonSocial(r.Context(), provider, state), code)
			return
		}
		code := q.Get("code")
		if state == "" || code == "" {
			h.redirectSocialError(w, r, provider, h.authSvc.AbandonSocial(r.Context(), provider, state), "missing_code")
			return
		}
		ticket, intent, err := h.authSvc.CompleteSocial(r.Context(), provider, state, code)
		if err != nil {
			h.redirectSocialError(w, r, provider, intent, socialErrorCode(err))
			return
		}
		dest := h.frontendBaseURL + "/auth/" + provider + "/callback?ticket=" + url.QueryEscape(ticket)
		http.Redirect(w, r, dest, http.StatusFound)
	}
}

// SocialComplete handles POST /auth/{provider}/complete — the web swaps the
// one-time ticket for JWTs.
func (h *AuthHandler) SocialComplete(provider string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req model.GoogleCompleteRequest
		if !DecodeJSON(w, r, &req) {
			return
		}
		if err := h.validate.Struct(req); err != nil {
			RespondError(w, http.StatusBadRequest, "validation failed: "+err.Error())
			return
		}
		resp, err := h.authSvc.ExchangeSignInTicket(r.Context(), req.Ticket, req.Device)
		trackSignIn(r, "login", provider, resp, err)
		if err != nil {
			if errors.Is(err, service.ErrInvalidSignInTicket) || errors.Is(err, service.ErrUserNotFound) {
				RespondError(w, http.StatusUnauthorized, err.Error())
				return
			}
			RespondError(w, http.StatusInternalServerError, "sign-in failed")
			return
		}
		RespondJSON(w, http.StatusOK, resp)
	}
}

func (h *AuthHandler) redirectSocialError(w http.ResponseWriter, r *http.Request, provider, intent, code string) {
	path := "/login"
	if strings.EqualFold(strings.TrimSpace(intent), "signup") {
		path = "/signup"
	}
	q := url.Values{"error": {code}, "provider": {provider}}
	http.Redirect(w, r, h.frontendBaseURL+path+"?"+q.Encode(), http.StatusFound)
}

func socialErrorCode(err error) string {
	switch {
	case errors.Is(err, service.ErrSocialAuthNotConfigured):
		return "not_configured"
	case errors.Is(err, service.ErrInvalidSocialState):
		return "invalid_state"
	case errors.Is(err, service.ErrSocialEmailNotVerified):
		return "unverified_email"
	default:
		return "failed"
	}
}
