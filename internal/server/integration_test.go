package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/parithosh/piecesoflife/internal/auth"
)

// TestAuthVerifyMagicLinkFlow walks a login token through its full lifecycle:
// first use mints a session and redirects home, second use bounces to
// error=used because consumption is atomic.
func TestAuthVerifyMagicLinkFlow(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()

	user := env.createUser(t, "Alice", "alice@example.com")

	raw, hash, err := auth.GenerateRandomToken(32)
	require.NoError(t, err)
	require.NoError(t, env.store.CreateAuthToken(
		ctx, user.ID, hash, "login", time.Now().Add(30*time.Minute)))

	// First use: session cookie set, redirected to /.
	rr := env.do(t, httptest.NewRequest(http.MethodGet, "/auth/verify?token="+raw, nil))
	require.Equal(t, http.StatusSeeOther, rr.Code)
	assert.Equal(t, "/", rr.Header().Get("Location"))

	session := findCookie(rr, "session")
	require.NotNil(t, session, "expected a session cookie to be set")
	assert.NotEmpty(t, session.Value)

	// The minted session works against an authed endpoint.
	meReq := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	meReq.AddCookie(session)

	meRR := env.do(t, meReq)
	assert.Equal(t, http.StatusOK, meRR.Code)
	assert.Contains(t, meRR.Body.String(), "alice@example.com")

	// Second use of the same token while logged out: already consumed,
	// automatically emails a fresh login link and informs the user.
	rr2 := env.do(t, httptest.NewRequest(http.MethodGet, "/auth/verify?token="+raw, nil))
	require.Equal(t, http.StatusSeeOther, rr2.Code)
	assert.Equal(t, "/login?error=used_resent", rr2.Header().Get("Location"))
	assert.Nil(t, findCookie(rr2, "session"), "consumed token must not mint a session")

	// Clicking the same link while already signed in goes straight home
	// without error or extra email.
	authedReq := httptest.NewRequest(http.MethodGet, "/auth/verify?token="+raw, nil)
	authedReq.AddCookie(session)
	rr3 := env.do(t, authedReq)
	require.Equal(t, http.StatusSeeOther, rr3.Code)
	assert.Equal(t, "/", rr3.Header().Get("Location"))
}

// TestAuthVerifyRejectsBadTokens covers expired, wrong-type, and unknown
// tokens presented to GET /auth/verify.
func TestAuthVerifyRejectsBadTokens(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()

	user := env.createUser(t, "Bob", "bob@example.com")

	tests := []struct {
		name         string
		createToken  bool
		tokenType    string
		expiresIn    time.Duration
		wantContains string
	}{
		{
			name:         "expired login token redirects with expired flag",
			createToken:  true,
			tokenType:    "login",
			expiresIn:    -time.Minute,
			wantContains: "expired=1",
		},
		{
			name:         "email_cta token is invalid at verify",
			createToken:  true,
			tokenType:    "email_cta",
			expiresIn:    30 * time.Minute,
			wantContains: "/login?error=invalid",
		},
		{
			name:         "unknown token is invalid",
			createToken:  false,
			wantContains: "/login?error=invalid",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw, hash, err := auth.GenerateRandomToken(32)
			require.NoError(t, err)

			if tt.createToken {
				require.NoError(t, env.store.CreateAuthToken(
					ctx, user.ID, hash, tt.tokenType, time.Now().Add(tt.expiresIn)))
			}

			rr := env.do(t, httptest.NewRequest(
				http.MethodGet, "/auth/verify?token="+raw, nil))

			require.Equal(t, http.StatusSeeOther, rr.Code)
			assert.Contains(t, rr.Header().Get("Location"), tt.wantContains)
			assert.Nil(t, findCookie(rr, "session"),
				"rejected token must not mint a session")
		})
	}
}

// TestCSRFEnforcement verifies the double-submit + HMAC-signature CSRF check
// on a mutating API route, running through the full middleware chain.
func TestCSRFEnforcement(t *testing.T) {
	env := newIntegrationEnv(t)

	user := env.createUser(t, "Carol", "carol@example.com")
	session := env.sessionCookie(t, user.ID)
	_, questionIDs := env.seedIssue(t, "collecting", 5, 2026, 1)

	body := fmt.Sprintf(`{"question_id":%d}`, questionIDs[0])

	cookie, header := csrfPair()
	otherToken := auth.GenerateSignedCSRFToken(integrationSessionSecret)

	tests := []struct {
		name       string
		cookie     *http.Cookie
		header     string
		wantStatus int
	}{
		{
			name:       "missing header is rejected",
			cookie:     cookie,
			header:     "",
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "header not matching cookie is rejected",
			cookie:     cookie,
			header:     otherToken,
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "header without cookie is rejected",
			cookie:     nil,
			header:     header,
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "matching signed pair is accepted",
			cookie:     cookie,
			header:     header,
			wantStatus: http.StatusCreated,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := newJSONRequest(http.MethodPost, "/api/responses", body)
			req.AddCookie(session)

			if tt.cookie != nil {
				req.AddCookie(tt.cookie)
			}

			if tt.header != "" {
				req.Header.Set("X-CSRF-Token", tt.header)
			}

			rr := env.do(t, req)

			assert.Equal(t, tt.wantStatus, rr.Code, "body: %s", rr.Body.String())

			if tt.wantStatus == http.StatusForbidden {
				assert.Contains(t, rr.Body.String(), "CSRF token mismatch")
			}
		})
	}
}

// TestLoginFormNoJS exercises the form-encoded POST /login fallback, which is
// exempt from CSRF and must never reveal whether an email address exists —
// including through the rate limiter: known and unknown addresses must
// produce the identical response sequence (3× sent, then rate_limited).
func TestLoginFormNoJS(t *testing.T) {
	env := newIntegrationEnv(t)

	env.createUser(t, "Dave", "dave@example.com")

	post := func(email string) string {
		form := url.Values{"email": {email}}
		req := httptest.NewRequest(http.MethodPost, "/login",
			strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		rr := env.do(t, req)
		require.Equal(t, http.StatusSeeOther, rr.Code)

		return rr.Header().Get("Location")
	}

	assert.Equal(t, "/login?error=email", post("invalid"), "malformed email")

	// Identical distribution for a real account and a ghost: three sends,
	// then the rate limiter — indistinguishable from the outside.
	for _, email := range []string{"dave@example.com", "ghost@example.com"} {
		for i := 1; i <= 3; i++ {
			assert.Equal(t, "/login?sent=1", post(email),
				"%s attempt %d should read as sent", email, i)
		}
		assert.Equal(t, "/login?error=rate_limited", post(email),
			"%s attempt 4 should rate limit", email)
	}
}

// TestAutosaveVersionConflict verifies optimistic concurrency on
// PUT /api/responses/{id}/autosave through the full stack: a stale version
// gets 409 with the current version in the body; the correct version saves
// and increments.
func TestAutosaveVersionConflict(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()

	user := env.createUser(t, "Erin", "erin@example.com")
	session := env.sessionCookie(t, user.ID)
	_, questionIDs := env.seedIssue(t, "collecting", 5, 2026, 1)

	responseID, err := env.store.CreateResponse(ctx, user.ID, questionIDs[0])
	require.NoError(t, err)

	resp, err := env.store.GetResponseByID(ctx, responseID)
	require.NoError(t, err)

	csrfCookie, csrfHeader := csrfPair()
	target := fmt.Sprintf("/api/responses/%d/autosave", responseID)

	autosave := func(version int, content string) *httptest.ResponseRecorder {
		body := fmt.Sprintf(
			`{"version":%d,"blocks":[{"type":"text","content":%q,"sort_order":0}]}`,
			version, content)

		req := newJSONRequest(http.MethodPut, target, body)
		req.AddCookie(session)
		req.AddCookie(csrfCookie)
		req.Header.Set("X-CSRF-Token", csrfHeader)

		return env.do(t, req)
	}

	// Stale version → 409 with the current version echoed back.
	rr := autosave(resp.Version+7, "stale write")
	require.Equal(t, http.StatusConflict, rr.Code, "body: %s", rr.Body.String())

	var conflict struct {
		Error          string `json:"error"`
		CurrentVersion int    `json:"current_version"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &conflict))
	assert.Equal(t, "version_conflict", conflict.Error)
	assert.Equal(t, resp.Version, conflict.CurrentVersion)

	// Correct version → 200 and the version increments.
	rr = autosave(resp.Version, "fresh write")
	require.Equal(t, http.StatusOK, rr.Code, "body: %s", rr.Body.String())

	var saved struct {
		Version int `json:"version"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &saved))
	assert.Equal(t, resp.Version+1, saved.Version)

	updated, err := env.store.GetResponseByID(ctx, responseID)
	require.NoError(t, err)
	assert.Equal(t, resp.Version+1, updated.Version)

	blocks, err := env.store.ListBlocksByResponse(ctx, responseID)
	require.NoError(t, err)
	require.Len(t, blocks, 1)
	require.NotNil(t, blocks[0].Content)
	assert.Equal(t, "fresh write", *blocks[0].Content)
}

// TestMementoAccessControl covers /m/{id} visibility: anonymous viewers are
// redirected to /login unless AllowPublicMementos is on; members always see
// published mementos; unknown IDs 404.
func TestMementoAccessControl(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()

	author := env.createUser(t, "Frank", "frank@example.com")
	session := env.sessionCookie(t, author.ID)

	// A memento requires a submitted (non-draft) response on a published
	// issue; responses can only be created while collecting.
	issueID, questionIDs := env.seedIssue(t, "collecting", 5, 2026, 1)

	responseID, err := env.store.CreateResponse(ctx, author.ID, questionIDs[0])
	require.NoError(t, err)
	require.NoError(t, env.store.SubmitResponse(ctx, responseID))
	require.NoError(t, env.store.PublishIssue(ctx, issueID))

	respRow, err := env.store.GetResponseByID(ctx, responseID)
	require.NoError(t, err)
	require.NotEmpty(t, respRow.ShareToken)

	tests := []struct {
		name         string
		allowPublic  bool
		authed       bool
		path         string
		wantStatus   int
		wantLocation string
	}{
		{
			name:        "anonymous gets 404 when public mementos off (no existence oracle)",
			allowPublic: false,
			authed:      false,
			path:        "/m/" + respRow.ShareToken,
			wantStatus:  http.StatusNotFound,
		},
		{
			name:        "anonymous cannot enumerate numeric response ID even when public mementos on",
			allowPublic: true,
			authed:      false,
			path:        fmt.Sprintf("/m/%d", responseID),
			wantStatus:  http.StatusNotFound,
		},
		{
			name:        "member sees memento by share token when public mementos off",
			allowPublic: false,
			authed:      true,
			path:        "/m/" + respRow.ShareToken,
			wantStatus:  http.StatusOK,
		},
		{
			name:         "member legacy numeric bookmark redirects to share token",
			allowPublic:  false,
			authed:       true,
			path:         fmt.Sprintf("/m/%d", responseID),
			wantStatus:   http.StatusFound,
			wantLocation: "/m/" + respRow.ShareToken,
		},
		{
			name:        "anonymous sees memento by share token when public mementos on",
			allowPublic: true,
			authed:      false,
			path:        "/m/" + respRow.ShareToken,
			wantStatus:  http.StatusOK,
		},
		{
			name:        "unknown memento is 404",
			allowPublic: true,
			authed:      false,
			path:        "/m/nonexistent-token",
			wantStatus:  http.StatusNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env.setPublicMementos(t, tt.allowPublic)

			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			if tt.authed {
				req.AddCookie(session)
			}

			rr := env.do(t, req)

			require.Equal(t, tt.wantStatus, rr.Code, "body: %s", rr.Body.String())
			assert.Equal(t, "noindex, nofollow", rr.Header().Get("X-Robots-Tag"))

			if tt.wantLocation != "" {
				assert.Equal(t, tt.wantLocation, rr.Header().Get("Location"))
			}

			if tt.wantStatus == http.StatusOK {
				assert.Contains(t, rr.Body.String(), "Integration question 1?")
			}
		})
	}

	// Archiving the circle closes its share links to members and the public.
	env.setPublicMementos(t, true)
	issue, err := env.store.GetIssueByID(ctx, issueID)
	require.NoError(t, err)
	require.NoError(t, env.store.SetGroupActive(ctx, issue.GroupID, false))

	for _, authed := range []bool{false, true} {
		req := httptest.NewRequest(http.MethodGet, "/m/"+respRow.ShareToken, nil)
		if authed {
			req.AddCookie(session)
		}
		assert.Equal(t, http.StatusNotFound, env.do(t, req).Code, "authed=%v", authed)
	}
}

// TestCoveredPhotoLifecycle verifies the consumer-visible contract across
// authoring, published reading, Media, archive covers, and mementos.
func TestCoveredPhotoLifecycle(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()

	member := env.createUser(t, "Leela", "leela@example.com")
	other := env.createUser(t, "Nikhil", "nikhil@example.com")
	session := env.sessionCookie(t, member.ID)
	otherSession := env.sessionCookie(t, other.ID)
	csrfCookie, csrfHeader := csrfPair()

	issueID, questionIDs := env.seedIssue(t, "collecting", 9, 2026, 2)
	coveredResponseID, err := env.store.CreateResponse(ctx, member.ID, questionIDs[0])
	require.NoError(t, err)
	uncoveredResponseID, err := env.store.CreateResponse(ctx, member.ID, questionIDs[1])
	require.NoError(t, err)

	coveredPath := filepath.Join(env.srv.config.UploadPath, "covered.jpg")
	uncoveredPath := filepath.Join(env.srv.config.UploadPath, "uncovered.jpg")
	dumpPath := filepath.Join(env.srv.config.UploadPath, "dump-covered.jpg")
	hiddenCaption := "The costume reveal"

	coveredBlockID, err := env.store.CreateBlock(ctx, coveredResponseID, "photo",
		nil, &coveredPath, &hiddenCaption, nil, 0)
	require.NoError(t, err)
	_, err = env.store.CreateBlock(ctx, uncoveredResponseID, "photo",
		nil, &uncoveredPath, nil, nil, 0)
	require.NoError(t, err)
	dumpID, err := env.store.CreateDumpItem(ctx, issueID, member.ID, "photo",
		nil, dumpPath, nil)
	require.NoError(t, err)

	patchCover := func(sess *http.Cookie, target, body string) *httptest.ResponseRecorder {
		req := newJSONRequest(http.MethodPatch, target, body)
		req.AddCookie(sess)
		req.AddCookie(csrfCookie)
		req.Header.Set("X-CSRF-Token", csrfHeader)
		return env.do(t, req)
	}

	responseTarget := fmt.Sprintf("/api/blocks/%d/cover", coveredBlockID)
	rr := patchCover(session, responseTarget,
		`{"is_covered":true,"cover_note":"  A costume surprise  "}`)
	require.Equal(t, http.StatusOK, rr.Code, "cover response photo: %s", rr.Body.String())

	block, err := env.store.GetBlockByID(ctx, coveredBlockID)
	require.NoError(t, err)
	assert.True(t, block.IsCovered)
	require.NotNil(t, block.CoverNote)
	assert.Equal(t, "A costume surprise", *block.CoverNote)
	// Omitting the required state must not turn an existing cover off.
	rr = patchCover(session, responseTarget, `{"cover_note":"replace it"}`)
	assert.Equal(t, http.StatusBadRequest, rr.Code)
	block, err = env.store.GetBlockByID(ctx, coveredBlockID)
	require.NoError(t, err)
	assert.True(t, block.IsCovered)
	require.NotNil(t, block.CoverNote)
	assert.Equal(t, "A costume surprise", *block.CoverNote)

	// Another member cannot change the author's presentation choice.
	assert.Equal(t, http.StatusForbidden,
		patchCover(otherSession, responseTarget,
			`{"is_covered":false,"cover_note":""}`).Code)

	dumpTarget := fmt.Sprintf("/api/dump/%d/cover", dumpID)
	rr = patchCover(session, dumpTarget,
		`{"is_covered":true,"cover_note":"A second surprise"}`)
	require.Equal(t, http.StatusOK, rr.Code, "cover dump photo: %s", rr.Body.String())

	require.NoError(t, env.store.SubmitResponse(ctx, coveredResponseID))
	require.NoError(t, env.store.SubmitResponse(ctx, uncoveredResponseID))
	require.NoError(t, env.store.PublishIssue(ctx, issueID))

	issueReq := httptest.NewRequest(http.MethodGet, "/issues/2026/9", nil)
	issueReq.AddCookie(session)
	issuePage := env.do(t, issueReq)
	require.Equal(t, http.StatusOK, issuePage.Code)
	assert.Contains(t, issuePage.Body.String(),
		fmt.Sprintf(`data-covered-key="response:%d"`, coveredBlockID))
	assert.Contains(t, issuePage.Body.String(),
		fmt.Sprintf(`data-covered-key="dump:%d"`, dumpID))
	assert.Contains(t, issuePage.Body.String(), "A costume surprise")
	assert.Contains(t, issuePage.Body.String(), "data-covered-caption hidden")

	albumReq := httptest.NewRequest(http.MethodGet, "/api/albums", nil)
	albumReq.AddCookie(session)
	albumRR := env.do(t, albumReq)
	require.Equal(t, http.StatusOK, albumRR.Code)

	var album struct {
		Items []mediaEntry `json:"items"`
	}
	require.NoError(t, json.NewDecoder(albumRR.Body).Decode(&album))
	var foundResponse, foundDump bool
	for _, item := range album.Items {
		switch {
		case item.Source == "response" && item.ID == coveredBlockID:
			foundResponse = true
			assert.True(t, item.IsCovered)
			require.NotNil(t, item.CoverNote)
			assert.Equal(t, "A costume surprise", *item.CoverNote)
		case item.Source == "dump" && item.ID == dumpID:
			foundDump = true
			assert.True(t, item.IsCovered)
		}
	}
	assert.True(t, foundResponse, "covered answer photo must remain discoverable in Media")
	assert.True(t, foundDump, "covered dump photo must remain discoverable in Media")

	archiveReq := httptest.NewRequest(http.MethodGet, "/issues", nil)
	archiveReq.AddCookie(session)
	archive := env.do(t, archiveReq)
	require.Equal(t, http.StatusOK, archive.Code)
	assert.Contains(t, archive.Body.String(), "/uploads/uncovered.jpg")
	assert.NotContains(t, archive.Body.String(), "/uploads/covered.jpg",
		"covered photo must not become archive cover art")

	coveredResp, err := env.store.GetResponseByID(ctx, coveredResponseID)
	require.NoError(t, err)
	mementoReq := httptest.NewRequest(http.MethodGet, "/m/"+coveredResp.ShareToken, nil)
	mementoReq.AddCookie(session)
	memento := env.do(t, mementoReq)
	require.Equal(t, http.StatusOK, memento.Code)
	assert.Contains(t, memento.Body.String(),
		fmt.Sprintf(`data-covered-key="response:%d"`, coveredBlockID))
	assert.NotContains(t, memento.Body.String(), `property="og:image"`,
		"covered photo must not become an unsolicited social preview")

	assert.Equal(t, http.StatusConflict,
		patchCover(session, dumpTarget,
			`{"is_covered":false,"cover_note":""}`).Code,
		"cover metadata closes when the issue is published")
}

// TestIssuePageQuestionClamping verifies the ?q deep-link parameter is
// clamped server-side to [1, len(questions)] on the published issue page.
func TestIssuePageQuestionClamping(t *testing.T) {
	env := newIntegrationEnv(t)

	user := env.createUser(t, "Grace", "grace@example.com")
	session := env.sessionCookie(t, user.ID)
	env.seedIssue(t, "published", 5, 2026, 3)

	tests := []struct {
		name string
		q    string
		want string
	}{
		{
			name: "above range clamps to last question",
			q:    "99",
			want: "Question 3 of 3",
		},
		{
			name: "zero falls back to the cover",
			q:    "0",
			want: `pl-issue is-cover"`,
		},
		{
			name: "garbage falls back to the cover",
			q:    "banana",
			want: `pl-issue is-cover"`,
		},
		{
			name: "in-range value is honored",
			q:    "2",
			want: "Question 2 of 3",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/issues/2026/5?q="+tt.q, nil)
			req.AddCookie(session)

			rr := env.do(t, req)

			require.Equal(t, http.StatusOK, rr.Code)
			assert.Contains(t, rr.Body.String(), tt.want)
		})
	}
}

// TestIssueSummaryLeavesOutBlankAnswers verifies the summary lists who
// answered each question, but nobody who sent a blank answer: that would
// point out who skipped it.
func TestIssueSummaryLeavesOutBlankAnswers(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()

	wrote := env.createUser(t, "Grace", "grace@example.com")
	blank := env.createUser(t, "Mallory", "mallory@example.com")
	issueID, questionIDs := env.seedIssue(t, "collecting", 5, 2026, 1)

	for id, text := range map[int64]string{wrote.ID: "A tomato", blank.ID: "  "} {
		respID, err := env.store.CreateResponse(ctx, id, questionIDs[0])
		require.NoError(t, err)
		_, err = env.store.CreateBlock(ctx, respID, "text", &text, nil, nil, nil, 0)
		require.NoError(t, err)
		require.NoError(t, env.store.SubmitResponse(ctx, respID))
	}
	require.NoError(t, env.store.PublishIssue(ctx, issueID))

	req := httptest.NewRequest(http.MethodGet, "/issues/2026/5", nil)
	req.AddCookie(env.sessionCookie(t, wrote.ID))
	rr := env.do(t, req)
	require.Equal(t, http.StatusOK, rr.Code)

	_, rest, found := strings.Cut(rr.Body.String(), `class="pl-cover"`)
	require.True(t, found, "issue opens on its summary")
	summary, _, found := strings.Cut(rest, `class="published-spread"`)
	require.True(t, found, "summary comes before the questions")
	assert.Contains(t, summary, "With Grace<")
	assert.Contains(t, summary, `title="Grace"`)
	assert.NotContains(t, summary, "Mallory")
}

// TestIssuePageNumbersEditions verifies the colophon's issue number: a place
// in edition order among published issues, whatever order they were created in.
func TestIssuePageNumbersEditions(t *testing.T) {
	env := newIntegrationEnv(t)
	memberID := env.createUserWithRole(t, "Member", "member@example.com", "member").ID
	session := env.sessionCookie(t, memberID)

	env.seedIssue(t, "published", 5, 2026, 1)
	env.seedIssue(t, "published", 12, 2025, 1)
	env.seedIssue(t, "published", 2, 2026, 1)
	env.seedIssue(t, "collecting", 3, 2026, 1)

	for path, want := range map[string]string{
		"/issues/2025/12": `data-number="1"`,
		"/issues/2026/2":  `data-number="2"`,
		"/issues/2026/5":  `data-number="3"`,
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(session)

		rr := env.do(t, req)

		require.Equal(t, http.StatusOK, rr.Code, path)
		assert.Contains(t, rr.Body.String(), want, path)
	}
}

// TestManualPublishSchedulesNextIssue verifies that publishing an issue
// through the admin API queues the create_next_issue scheduler event when
// auto-create is on (previously only the scheduler's auto-publish path did,
// so manually published loops stalled on "no active issue"), and that the
// admin dashboard + member archive surface the scheduled open time.
func TestManualPublishSchedulesNextIssue(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()

	settings, err := env.store.GetSettings(ctx, 1)
	require.NoError(t, err, "load settings")
	settings.AutoCreateEnabled = true
	require.NoError(t, env.store.UpdateSettings(ctx, settings), "enable auto-create")

	adminID := env.createUserWithRole(t, "Admin", "admin@example.com", "admin").ID
	session := env.sessionCookie(t, adminID)
	csrfCookie, csrfHeader := csrfPair()

	issueID, _ := env.seedIssue(t, "collecting", 6, 2026, 2)

	req := httptest.NewRequest(http.MethodPost,
		fmt.Sprintf("/api/issues/%d/publish", issueID), nil)
	req.AddCookie(session)
	req.AddCookie(csrfCookie)
	req.Header.Set("X-CSRF-Token", csrfHeader)

	rr := env.do(t, req)
	require.Equal(t, http.StatusOK, rr.Code, "publish: %s", rr.Body.String())

	ev, err := env.store.GetNextPendingEventByType(ctx, "create_next_issue")
	require.NoError(t, err, "query next event")
	require.NotNil(t, ev, "manual publish must queue create_next_issue")
	assert.True(t, ev.ScheduledAt.After(time.Now()), "next issue opens in the future")

	// Admin dashboard shows when the next round opens.
	dashReq := httptest.NewRequest(http.MethodGet, "/admin", nil)
	dashReq.AddCookie(session)
	dash := env.do(t, dashReq)
	require.Equal(t, http.StatusOK, dash.Code)
	assert.Contains(t, dash.Body.String(), "opens automatically on")

	// Member-facing archive shows the same schedule.
	archReq := httptest.NewRequest(http.MethodGet, "/issues", nil)
	archReq.AddCookie(session)
	arch := env.do(t, archReq)
	require.Equal(t, http.StatusOK, arch.Code)
	assert.Contains(t, arch.Body.String(), "The next issue opens")
}

// TestManualPublishRespectsAutoCreateOff verifies no next-issue event is
// queued when the admin has auto-create disabled. Auto-create is seeded ON
// by default, so the test turns it off explicitly.
func TestManualPublishRespectsAutoCreateOff(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()

	settings, err := env.store.GetSettings(ctx, 1)
	require.NoError(t, err, "load settings")
	settings.AutoCreateEnabled = false
	require.NoError(t, env.store.UpdateSettings(ctx, settings), "disable auto-create")

	adminID := env.createUserWithRole(t, "Admin", "admin@example.com", "admin").ID
	session := env.sessionCookie(t, adminID)
	csrfCookie, csrfHeader := csrfPair()

	issueID, _ := env.seedIssue(t, "collecting", 6, 2026, 1)

	req := httptest.NewRequest(http.MethodPost,
		fmt.Sprintf("/api/issues/%d/publish", issueID), nil)
	req.AddCookie(session)
	req.AddCookie(csrfCookie)
	req.Header.Set("X-CSRF-Token", csrfHeader)

	rr := env.do(t, req)
	require.Equal(t, http.StatusOK, rr.Code, "publish: %s", rr.Body.String())

	ev, err := env.store.GetNextPendingEventByType(ctx, "create_next_issue")
	require.NoError(t, err, "query next event")
	assert.Nil(t, ev, "auto-create off must not queue a next issue")
}

// TestDumpUploadLifecycle exercises the photo & video dump API end to end:
// a member uploads a photo to a collecting issue, it renders on the respond
// page and (after publish) on the issue's collage page, deletes are owner-
// scoped, and the dump closes once the issue is published.
func TestDumpUploadLifecycle(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()

	member := env.createUser(t, "Zara", "zara@example.com")
	other := env.createUser(t, "Anil", "anil@example.com")
	session := env.sessionCookie(t, member.ID)
	otherSession := env.sessionCookie(t, other.ID)
	csrfCookie, csrfHeader := csrfPair()

	issueID, _ := env.seedIssue(t, "collecting", 6, 2026, 1)

	// A tiny valid PNG (1×1) so content sniffing accepts the upload.
	png := []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D,
		0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1F, 0x15, 0xC4, 0x89, 0x00, 0x00, 0x00,
		0x0A, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9C, 0x63, 0x00, 0x01, 0x00, 0x00,
		0x05, 0x00, 0x01, 0x0D, 0x0A, 0x2D, 0xB4, 0x00, 0x00, 0x00, 0x00, 0x49,
		0x45, 0x4E, 0x44, 0xAE, 0x42, 0x60, 0x82,
	}

	upload := func(sess *http.Cookie) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		part, err := mw.CreateFormFile("media", "dump.png")
		require.NoError(t, err)
		_, err = part.Write(png)
		require.NoError(t, err)
		require.NoError(t, mw.WriteField("kind", "photo"))
		require.NoError(t, mw.Close())

		req := httptest.NewRequest(http.MethodPost,
			fmt.Sprintf("/api/issues/%d/dump", issueID), &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.AddCookie(sess)
		req.AddCookie(csrfCookie)
		req.Header.Set("X-CSRF-Token", csrfHeader)

		return env.do(t, req)
	}

	rr := upload(session)
	require.Equal(t, http.StatusCreated, rr.Code, "upload: %s", rr.Body.String())

	items, err := env.store.ListDumpItemsForUser(ctx, issueID, member.ID)
	require.NoError(t, err)
	require.Len(t, items, 1)

	// The respond page shows the member's own dump thumbnail.
	respondReq := httptest.NewRequest(http.MethodGet,
		fmt.Sprintf("/issues/%d/respond", issueID), nil)
	respondReq.AddCookie(session)
	respond := env.do(t, respondReq)
	require.Equal(t, http.StatusOK, respond.Code)
	assert.Contains(t, respond.Body.String(), "pl-dump-thumb")

	// Another member cannot delete someone else's item.
	delReq := httptest.NewRequest(http.MethodDelete,
		fmt.Sprintf("/api/dump/%d", items[0].ID), nil)
	delReq.AddCookie(otherSession)
	delReq.AddCookie(csrfCookie)
	delReq.Header.Set("X-CSRF-Token", csrfHeader)
	require.Equal(t, http.StatusForbidden, env.do(t, delReq).Code)

	// Publish: the collage closer renders on the issue page, and the dump
	// no longer accepts uploads or deletes.
	require.NoError(t, env.store.PublishIssue(ctx, issueID))

	pageReq := httptest.NewRequest(http.MethodGet, "/issues/2026/6", nil)
	pageReq.AddCookie(session)
	page := env.do(t, pageReq)
	require.Equal(t, http.StatusOK, page.Code)
	assert.Contains(t, page.Body.String(), "The photo &amp; video dump")
	assert.Contains(t, page.Body.String(), "pl-collage-item")
	assert.Contains(t, page.Body.String(), "Zara")

	// ?q=2 (question count 1 + dump page) resolves to the dump page rather
	// than clamping back to the last question.
	deepReq := httptest.NewRequest(http.MethodGet, "/issues/2026/6?q=2", nil)
	deepReq.AddCookie(session)
	deep := env.do(t, deepReq)
	require.Equal(t, http.StatusOK, deep.Code)
	assert.Contains(t, deep.Body.String(), "Question 2 of 2",
		"?q clamp must allow the dump page beyond the question count")

	require.Equal(t, http.StatusConflict, upload(session).Code,
		"dump must close at publish")

	ownDelReq := httptest.NewRequest(http.MethodDelete,
		fmt.Sprintf("/api/dump/%d", items[0].ID), nil)
	ownDelReq.AddCookie(session)
	ownDelReq.AddCookie(csrfCookie)
	ownDelReq.Header.Set("X-CSRF-Token", csrfHeader)
	require.Equal(t, http.StatusConflict, env.do(t, ownDelReq).Code,
		"deletes must close at publish")
}

// TestDumpCaptionLifecycle covers captioning a dump item: the owner can set,
// trim, and clear it, strangers can't touch it, over-long text is refused,
// the caption reaches the published collage, and the window closes at
// publish like every other dump edit.
func TestDumpCaptionLifecycle(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()

	member := env.createUser(t, "Zara", "zara@example.com")
	other := env.createUser(t, "Anil", "anil@example.com")
	session := env.sessionCookie(t, member.ID)
	otherSession := env.sessionCookie(t, other.ID)
	csrfCookie, csrfHeader := csrfPair()

	issueID, _ := env.seedIssue(t, "collecting", 6, 2026, 1)

	itemID, err := env.store.CreateDumpItem(ctx, issueID, member.ID, "photo",
		nil, "/2026/06/beach.jpg", nil)
	require.NoError(t, err)

	caption := func(sess *http.Cookie, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPatch,
			fmt.Sprintf("/api/dump/%d", itemID), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(sess)
		req.AddCookie(csrfCookie)
		req.Header.Set("X-CSRF-Token", csrfHeader)

		return env.do(t, req)
	}

	// Surrounding whitespace is trimmed on the way in.
	rr := caption(session, `{"caption":"  low tide, high spirits  "}`)
	require.Equal(t, http.StatusOK, rr.Code, "caption: %s", rr.Body.String())

	item, err := env.store.GetDumpItemByID(ctx, itemID)
	require.NoError(t, err)
	require.NotNil(t, item.Caption)
	assert.Equal(t, "low tide, high spirits", *item.Caption)

	// Someone else's dump item is off limits.
	require.Equal(t, http.StatusForbidden, caption(otherSession, `{"caption":"mine now"}`).Code)

	// Over the cap is refused, and the stored caption is untouched.
	long, err := json.Marshal(map[string]string{
		"caption": strings.Repeat("é", maxDumpCaptionRunes+1),
	})
	require.NoError(t, err)
	require.Equal(t, http.StatusUnprocessableEntity, caption(session, string(long)).Code)

	item, err = env.store.GetDumpItemByID(ctx, itemID)
	require.NoError(t, err)
	require.NotNil(t, item.Caption)
	assert.Equal(t, "low tide, high spirits", *item.Caption)

	// The caption rides along to the published collage.
	require.NoError(t, env.store.PublishIssue(ctx, issueID))

	pageReq := httptest.NewRequest(http.MethodGet, "/issues/2026/6", nil)
	pageReq.AddCookie(session)
	page := env.do(t, pageReq)
	require.Equal(t, http.StatusOK, page.Code)
	assert.Contains(t, page.Body.String(), "low tide, high spirits")

	// Captions close with the rest of the dump once the issue is out.
	require.Equal(t, http.StatusConflict, caption(session, `{"caption":"too late"}`).Code)
}

// TestDumpCaptionClears checks that an empty caption blanks the column
// rather than storing an empty string — every reader treats NULL as
// "no caption".
func TestDumpCaptionClears(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()

	member := env.createUser(t, "Zara", "zara@example.com")
	session := env.sessionCookie(t, member.ID)
	csrfCookie, csrfHeader := csrfPair()

	issueID, _ := env.seedIssue(t, "collecting", 6, 2026, 1)

	existing := "sunset, badly framed"
	itemID, err := env.store.CreateDumpItem(ctx, issueID, member.ID, "photo",
		nil, "/2026/06/sunset.jpg", &existing)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPatch,
		fmt.Sprintf("/api/dump/%d", itemID), strings.NewReader(`{"caption":"   "}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(session)
	req.AddCookie(csrfCookie)
	req.Header.Set("X-CSRF-Token", csrfHeader)
	require.Equal(t, http.StatusOK, env.do(t, req).Code)

	item, err := env.store.GetDumpItemByID(ctx, itemID)
	require.NoError(t, err)
	assert.Nil(t, item.Caption)
}

// TestUpcomingDraftLifecycle covers the pre-created next round: publishing
// an issue creates a draft that accepts question suggestions (but not
// answers) until the scheduler opens it, at which point the suggestions
// lead the question list.
func TestUpcomingDraftLifecycle(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()

	adminID := env.createUserWithRole(t, "Admin", "admin@example.com", "admin").ID
	session := env.sessionCookie(t, adminID)
	csrfCookie, csrfHeader := csrfPair()

	issueID, _ := env.seedIssue(t, "collecting", 6, 2026, 1)

	pubReq := httptest.NewRequest(http.MethodPost,
		fmt.Sprintf("/api/issues/%d/publish", issueID), nil)
	pubReq.AddCookie(session)
	pubReq.AddCookie(csrfCookie)
	pubReq.Header.Set("X-CSRF-Token", csrfHeader)
	require.Equal(t, http.StatusOK, env.do(t, pubReq).Code)

	// Publish pre-created the next round as an upcoming draft.
	draft, err := env.store.GetUpcomingDraftIssue(ctx, 1)
	require.NoError(t, err)
	require.NotNil(t, draft, "publish must pre-create the next draft")
	assert.Equal(t, "draft", draft.Status)
	assert.True(t, draft.OpensAt.After(time.Now()), "draft opens in the future")

	// The upcoming draft is not the active issue — the dashboard keeps its
	// "no active issue / next opens" framing.
	active, err := env.store.HasActiveIssue(ctx, 1)
	require.NoError(t, err)
	assert.False(t, active, "future draft must not count as active")

	// The published reading view offers the next-issue suggestion card.
	readReq := httptest.NewRequest(http.MethodGet, "/issues/2026/6", nil)
	readReq.AddCookie(session)
	read := env.do(t, readReq)
	require.Equal(t, http.StatusOK, read.Code)
	assert.Contains(t, read.Body.String(), "Suggest a question for the next issue")

	// Members can suggest questions to the draft...
	suggest := func() *httptest.ResponseRecorder {
		body := strings.NewReader(fmt.Sprintf(
			`{"issue_id": %d, "text": "What did the last issue make you want to ask?"}`, draft.ID))
		req := httptest.NewRequest(http.MethodPost, "/api/questions/submit", body)
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(session)
		req.AddCookie(csrfCookie)
		req.Header.Set("X-CSRF-Token", csrfHeader)
		return env.do(t, req)
	}
	require.Equal(t, http.StatusCreated, suggest().Code, "suggestions land in the upcoming draft")

	// ...but cannot answer it yet.
	respondReq := httptest.NewRequest(http.MethodGet,
		fmt.Sprintf("/issues/%d/respond", draft.ID), nil)
	respondReq.AddCookie(session)
	require.Equal(t, http.StatusForbidden, env.do(t, respondReq).Code,
		"draft must not accept answers before it opens")

	// The scheduler fires: the draft opens with the suggestion leading.
	require.NoError(t, env.srv.CreateNextIssue(ctx, 1, draft.OpensAt))

	opened, err := env.store.GetIssueByID(ctx, draft.ID)
	require.NoError(t, err)
	assert.Equal(t, "collecting", opened.Status)

	questions, err := env.store.ListQuestionsByIssue(ctx, draft.ID)
	require.NoError(t, err)
	require.NotEmpty(t, questions)
	assert.Equal(t, "friend", questions[0].Source, "suggestion stays first")

	// Now the round is open: answering works, further "next round"
	// suggestions to a published issue are refused.
	respondReq2 := httptest.NewRequest(http.MethodGet,
		fmt.Sprintf("/issues/%d/respond", draft.ID), nil)
	respondReq2.AddCookie(session)
	require.Equal(t, http.StatusOK, env.do(t, respondReq2).Code)
}

// TestLiveQuestionEditing covers the dashboard's question editor API flow:
// admins can add (source defaults to 'admin' — previously rejected by the
// schema CHECK), edit, and remove questions on a collecting issue, and the
// dashboard exposes per-question answer counts for the "already answered"
// warning.
func TestLiveQuestionEditing(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()

	adminID := env.createUserWithRole(t, "Admin", "admin@example.com", "admin").ID
	member := env.createUser(t, "Zara", "zara@example.com")
	session := env.sessionCookie(t, adminID)
	csrfCookie, csrfHeader := csrfPair()

	issueID, questionIDs := env.seedIssue(t, "collecting", 6, 2026, 2)

	// Member answers question 1 — that question must carry a warning count.
	respID, err := env.store.CreateResponse(ctx, member.ID, questionIDs[0])
	require.NoError(t, err)
	_ = respID

	counts, err := env.store.CountResponsesByQuestion(ctx, issueID)
	require.NoError(t, err)
	assert.Equal(t, 1, counts[questionIDs[0]])
	assert.Equal(t, 0, counts[questionIDs[1]])

	authed := func(req *http.Request) *http.Request {
		req.AddCookie(session)
		req.AddCookie(csrfCookie)
		req.Header.Set("X-CSRF-Token", csrfHeader)
		return req
	}

	// Add with default source (the old CHECK constraint rejected 'admin').
	addReq := authed(newJSONRequest(http.MethodPost,
		fmt.Sprintf("/api/issues/%d/questions", issueID),
		`{"text": "A brand new prompt?"}`))
	addRR := env.do(t, addReq)
	require.Equal(t, http.StatusCreated, addRR.Code, "add: %s", addRR.Body.String())
	assert.Contains(t, addRR.Body.String(), `"source":"admin"`)

	// Edit the answered question — allowed (the warning is client-side).
	editReq := authed(newJSONRequest(http.MethodPatch,
		fmt.Sprintf("/api/questions/%d", questionIDs[0]),
		`{"text": "Integration question 1, reworded?"}`))
	editRR := env.do(t, editReq)
	require.Equal(t, http.StatusOK, editRR.Code, "edit: %s", editRR.Body.String())

	q, err := env.store.GetQuestionByID(ctx, questionIDs[0])
	require.NoError(t, err)
	assert.Equal(t, "Integration question 1, reworded?", q.Text)

	// Remove the unanswered question.
	delReq := authed(httptest.NewRequest(http.MethodDelete,
		fmt.Sprintf("/api/questions/%d", questionIDs[1]), nil))
	require.Equal(t, http.StatusNoContent, env.do(t, delReq).Code)

	// Reorder: reverse the remaining questions and save the new order.
	remaining, err := env.store.ListQuestionsByIssue(ctx, issueID)
	require.NoError(t, err)

	reversed := make([]string, 0, len(remaining))
	for i := len(remaining) - 1; i >= 0; i-- {
		reversed = append(reversed, fmt.Sprintf("%d", remaining[i].ID))
	}

	reorderReq := authed(newJSONRequest(http.MethodPost,
		fmt.Sprintf("/api/issues/%d/questions/reorder", issueID),
		fmt.Sprintf(`{"question_ids": [%s]}`, strings.Join(reversed, ","))))
	reorderRR := env.do(t, reorderReq)
	require.Equal(t, http.StatusOK, reorderRR.Code, "reorder: %s", reorderRR.Body.String())

	reordered, err := env.store.ListQuestionsByIssue(ctx, issueID)
	require.NoError(t, err)
	require.Len(t, reordered, len(remaining))
	assert.Equal(t, remaining[len(remaining)-1].ID, reordered[0].ID,
		"reversed order persisted")

	// A stale list (one ID missing) is rejected whole.
	staleReq := authed(newJSONRequest(http.MethodPost,
		fmt.Sprintf("/api/issues/%d/questions/reorder", issueID),
		fmt.Sprintf(`{"question_ids": [%d]}`, remaining[0].ID)))
	assert.Equal(t, http.StatusConflict, env.do(t, staleReq).Code,
		"partial order must be rejected")

	// Duplicate IDs pass the count guard but not the uniqueness one.
	dupIDs := append([]string{}, reversed[:len(reversed)-1]...)
	dupIDs = append(dupIDs, reversed[0])
	dupReq := authed(newJSONRequest(http.MethodPost,
		fmt.Sprintf("/api/issues/%d/questions/reorder", issueID),
		fmt.Sprintf(`{"question_ids": [%s]}`, strings.Join(dupIDs, ","))))
	assert.Equal(t, http.StatusConflict, env.do(t, dupReq).Code,
		"duplicate IDs must be rejected")

	// Members cannot suggest questions to the CURRENT round — suggestions
	// only land on the next (upcoming draft) issue.
	memberSession := env.sessionCookie(t, member.ID)
	suggestReq := newJSONRequest(http.MethodPost, "/api/questions/submit",
		fmt.Sprintf(`{"issue_id": %d, "text": "Sneaking one in?"}`, issueID))
	suggestReq.AddCookie(memberSession)
	suggestReq.AddCookie(csrfCookie)
	suggestReq.Header.Set("X-CSRF-Token", csrfHeader)
	assert.Equal(t, http.StatusConflict, env.do(t, suggestReq).Code,
		"collecting rounds accept no member suggestions")

	// Dashboard renders the editor with the answered warning count.
	dashReq := httptest.NewRequest(http.MethodGet, "/admin", nil)
	dashReq.AddCookie(session)
	dash := env.do(t, dashReq)
	require.Equal(t, http.StatusOK, dash.Code)
	assert.Contains(t, dash.Body.String(), "Questions in this round")
	assert.Contains(t, dash.Body.String(), "1 member already answered")
	assert.Contains(t, dash.Body.String(), "Integration question 1, reworded?")
}

// TestReminderScheduleAnchorsToDeadline locks in the reminder cadence: a
// reminder 3 days before the deadline, a final one 1 day before, both at a
// mid-morning local hour, and auto_close at the deadline. Short windows
// drop reminder slots that would fire with less than half a day's notice.
func TestReminderScheduleAnchorsToDeadline(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()

	adminID := env.createUserWithRole(t, "Admin", "admin@example.com", "admin").ID
	session := env.sessionCookie(t, adminID)
	csrfCookie, csrfHeader := csrfPair()

	authed := func(req *http.Request) *http.Request {
		req.AddCookie(session)
		req.AddCookie(csrfCookie)
		req.Header.Set("X-CSRF-Token", csrfHeader)
		return req
	}

	// pendingFor collects the unfired events of one issue, keyed by type.
	pendingFor := func(issueID int64) map[string]time.Time {
		events, err := env.store.GetPendingEvents(ctx)
		require.NoError(t, err)

		byType := make(map[string]time.Time, 4)
		for _, ev := range events {
			if ev.IssueID != nil && *ev.IssueID == issueID {
				byType[ev.EventType] = ev.ScheduledAt
			}
		}

		return byType
	}

	// Default 7-day window: both reminders fit.
	createRR := env.do(t, authed(newJSONRequest(http.MethodPost,
		"/api/issues", `{"title": "Round one"}`)))
	require.Equal(t, http.StatusCreated, createRR.Code, "create: %s", createRR.Body.String())

	issue, err := env.store.GetActiveIssue(ctx, 1)
	require.NoError(t, err)

	events := pendingFor(issue.ID)
	require.Contains(t, events, "reminder_1", "7-day window keeps the 3-days-out reminder")
	require.Contains(t, events, "reminder_2", "7-day window keeps the last-chance reminder")
	require.Contains(t, events, "admin_summary", "admin gets the pre-publish roster")
	require.Contains(t, events, "auto_close")

	// The seeded loop timezone is UTC.
	deadline := issue.Deadline.In(time.UTC)
	r1 := events["reminder_1"].In(time.UTC)
	r2 := events["reminder_2"].In(time.UTC)

	assert.Equal(t, deadline.AddDate(0, 0, -3).Format("2006-01-02"), r1.Format("2006-01-02"),
		"reminder_1 lands 3 days before the deadline")
	assert.Equal(t, deadline.AddDate(0, 0, -1).Format("2006-01-02"), r2.Format("2006-01-02"),
		"reminder_2 lands 1 day before the deadline")
	assert.Equal(t, 10, r1.Hour(), "reminders fire mid-morning local time")
	assert.Equal(t, 10, r2.Hour(), "reminders fire mid-morning local time")
	assert.True(t, events["admin_summary"].Equal(events["reminder_2"]),
		"admin summary rides the last-chance slot, the day before publish")
	assert.True(t, events["auto_close"].Equal(issue.Deadline), "auto_close at the deadline")

	// A 3-day window puts the 3-days-out slot at (or before) the open —
	// it is dropped; the last-chance reminder survives.
	setRR := env.do(t, authed(newJSONRequest(http.MethodPatch,
		"/api/admin/settings", `{"submission_window_days": 3}`)))
	require.Equal(t, http.StatusOK, setRR.Code, "settings: %s", setRR.Body.String())

	pubRR := env.do(t, authed(httptest.NewRequest(http.MethodPost,
		fmt.Sprintf("/api/issues/%d/publish", issue.ID), nil)))
	require.Equal(t, http.StatusOK, pubRR.Code, "publish: %s", pubRR.Body.String())

	shortRR := env.do(t, authed(newJSONRequest(http.MethodPost,
		"/api/issues", `{"title": "Short round"}`)))
	require.Equal(t, http.StatusCreated, shortRR.Code, "create short: %s", shortRR.Body.String())

	short, err := env.store.GetActiveIssue(ctx, 1)
	require.NoError(t, err)

	events = pendingFor(short.ID)
	assert.NotContains(t, events, "reminder_1", "3-day window drops the 3-days-out reminder")
	require.Contains(t, events, "reminder_2", "last-chance reminder survives a short window")
	require.Contains(t, events, "auto_close")

	// Extending to a deadline too close for any standard reminder slot
	// still nudges non-responders: an immediate reminder is queued in
	// place of the skipped slots (the extend dialog promises one).
	nearDeadline := time.Now().Add(20 * time.Hour)
	extRR := env.do(t, authed(newJSONRequest(http.MethodPost,
		fmt.Sprintf("/api/issues/%d/extend", short.ID),
		fmt.Sprintf(`{"new_deadline": %q}`, time.Now().Add(4*24*time.Hour).Format(time.RFC3339)))))
	require.Equal(t, http.StatusOK, extRR.Code, "extend far: %s", extRR.Body.String())

	// Shrink is not allowed via the API, so simulate a near deadline in
	// the store and extend by a few hours — no slot has 12h of lead.
	require.NoError(t, env.store.UpdateIssue(ctx, short.ID, nil, &nearDeadline))
	extRR = env.do(t, authed(newJSONRequest(http.MethodPost,
		fmt.Sprintf("/api/issues/%d/extend", short.ID),
		fmt.Sprintf(`{"new_deadline": %q}`, time.Now().Add(22*time.Hour).Format(time.RFC3339)))))
	require.Equal(t, http.StatusOK, extRR.Code, "extend near: %s", extRR.Body.String())

	events = pendingFor(short.ID)
	require.Contains(t, events, "reminder_2", "an immediate nudge replaces the skipped slots")
	assert.True(t, events["reminder_2"].Before(time.Now().Add(time.Minute)),
		"the fallback reminder fires on the next scheduler tick")
}

// TestEmailCTATokenReuse locks in the hardened ?auth= semantics: email_cta
// tokens are single-use (a second logged-out click cannot mint another session
// and instead auto-emails a fresh short-lived login link), while a visitor who
// already carries a live session passes straight through to the destination.
func TestEmailCTATokenReuse(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()

	user := env.createUser(t, "Fay", "fay@example.com")

	raw, hash, err := auth.GenerateRandomToken(32)
	require.NoError(t, err)
	require.NoError(t, env.store.CreateAuthToken(
		ctx, user.ID, hash, "email_cta", time.Now().Add(7*24*time.Hour)))

	// First use: mints a session and redirects to the target without ?auth=.
	rr := env.do(t, httptest.NewRequest(http.MethodGet, "/issues?auth="+raw, nil))
	require.Equal(t, http.StatusSeeOther, rr.Code)
	assert.Equal(t, "/issues", rr.Header().Get("Location"))
	require.NotNil(t, findCookie(rr, "session"), "first use logs in")

	// Second cold use (logged out, e.g. scanner prefetch or second device):
	// single-use token does not mint a session; instead auto-sends a fresh
	// login link and informs the user on /login.
	rr2 := env.do(t, httptest.NewRequest(http.MethodGet, "/issues?auth="+raw, nil))
	require.Equal(t, http.StatusSeeOther, rr2.Code)
	assert.Equal(t, "/login?error=used_resent", rr2.Header().Get("Location"))
	assert.Nil(t, findCookie(rr2, "session"), "consumed email_cta token must not mint a second session")

	// A visitor who is already logged in keeps their session — even when
	// the link carries an expired or consumed token.
	session := env.sessionCookie(t, user.ID)

	expRaw, expHash, err := auth.GenerateRandomToken(32)
	require.NoError(t, err)
	require.NoError(t, env.store.CreateAuthToken(
		ctx, user.ID, expHash, "email_cta", time.Now().Add(-time.Hour)))

	req := httptest.NewRequest(http.MethodGet, "/issues?auth="+expRaw, nil)
	req.AddCookie(session)
	rr3 := env.do(t, req)
	require.Equal(t, http.StatusSeeOther, rr3.Code)
	assert.Equal(t, "/issues", rr3.Header().Get("Location"),
		"a live session wins over a stale token")
}

// TestAdminSummaryEmail covers the pre-publish roster email: only admins
// receive it, sends land in the email log, and rounds that are no longer
// collecting are skipped silently.
func TestAdminSummaryEmail(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()

	adminID := env.createUserWithRole(t, "Admin", "admin@example.com", "admin").ID
	member := env.createUser(t, "Zara", "zara@example.com")

	issueID, questionIDs := env.seedIssue(t, "collecting", 6, 2026, 2)

	respID, err := env.store.CreateResponse(ctx, member.ID, questionIDs[0])
	require.NoError(t, err)
	require.NoError(t, env.store.SubmitResponse(ctx, respID))

	require.NoError(t, env.srv.SendAdminSummaryForIssue(ctx, issueID, nil))

	countSummaries := func() int {
		logs, _, err := env.store.ListEmailLogs(ctx, 1, 1, 100)
		require.NoError(t, err)

		n := 0
		for _, l := range logs {
			if l.Type != "admin_summary" {
				continue
			}
			n++
			require.NotNil(t, l.UserID)
			assert.Equal(t, adminID, *l.UserID, "only admins receive the roster")
			assert.Equal(t, "sent", l.Status)
		}

		return n
	}

	assert.Equal(t, 1, countSummaries(), "one summary, to the admin only")

	// Published rounds are skipped silently — no second log entry.
	require.NoError(t, env.store.PublishIssue(ctx, issueID))
	require.NoError(t, env.srv.SendAdminSummaryForIssue(ctx, issueID, nil))
	assert.Equal(t, 1, countSummaries(), "no summary after publish")
}

// TestAdminSettingsShowsEmailLog verifies the settings page renders the
// #email-log section the dashboard's "View log" link points at, with the
// recipient resolved from the users table.
func TestAdminSettingsShowsEmailLog(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()

	admin := env.createUserWithRole(t, "Admin", "admin@example.com", "admin")
	rita := env.createUser(t, "Rita Recipient", "rita@example.com")
	session := env.sessionCookie(t, admin.ID)

	groupID := int64(1)
	logID, err := env.store.LogEmail(ctx, &groupID, &rita.ID, nil,
		"invite", "pending", nil)
	require.NoError(t, err, "log email")

	now := time.Now()
	require.NoError(t, env.store.UpdateEmailLog(ctx, logID, "sent", &now, nil))

	req := httptest.NewRequest(http.MethodGet, "/admin/settings", nil)
	req.AddCookie(session)

	rr := env.do(t, req)
	require.Equal(t, http.StatusOK, rr.Code)

	body := rr.Body.String()
	assert.Contains(t, body, `id="email-log"`, "email-log anchor exists")
	assert.Contains(t, body, "Rita Recipient", "recipient name is resolved")
	assert.Contains(t, body, "badge-green", "sent status renders as a green badge")
}

// TestAnswerPhotoDeleteLifecycle exercises removing an uploaded image from
// an answer: the upload lands on disk, deletes are owner-scoped, and a
// successful delete removes both the block row and the file.
func TestAnswerPhotoDeleteLifecycle(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()

	member := env.createUser(t, "Zara", "zara@example.com")
	other := env.createUser(t, "Anil", "anil@example.com")
	session := env.sessionCookie(t, member.ID)
	otherSession := env.sessionCookie(t, other.ID)
	csrfCookie, csrfHeader := csrfPair()

	issueID, questionIDs := env.seedIssue(t, "collecting", 6, 2026, 1)

	responseID, err := env.store.CreateResponse(ctx, member.ID, questionIDs[0])
	require.NoError(t, err, "create response")

	// A tiny valid PNG (1×1) so content sniffing accepts the upload.
	png := []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D,
		0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1F, 0x15, 0xC4, 0x89, 0x00, 0x00, 0x00,
		0x0A, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9C, 0x63, 0x00, 0x01, 0x00, 0x00,
		0x05, 0x00, 0x01, 0x0D, 0x0A, 0x2D, 0xB4, 0x00, 0x00, 0x00, 0x00, 0x49,
		0x45, 0x4E, 0x44, 0xAE, 0x42, 0x60, 0x82,
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("media", "answer.png")
	require.NoError(t, err)
	_, err = part.Write(png)
	require.NoError(t, err)
	require.NoError(t, mw.WriteField("kind", "photo"))
	require.NoError(t, mw.Close())

	upReq := httptest.NewRequest(http.MethodPost,
		fmt.Sprintf("/api/responses/%d/blocks/upload", responseID), &buf)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upReq.AddCookie(session)
	upReq.AddCookie(csrfCookie)
	upReq.Header.Set("X-CSRF-Token", csrfHeader)

	up := env.do(t, upReq)
	require.Equal(t, http.StatusCreated, up.Code, "upload: %s", up.Body.String())

	blocks, err := env.store.ListBlocksByResponse(ctx, responseID)
	require.NoError(t, err)
	require.Len(t, blocks, 1)
	require.NotNil(t, blocks[0].FilePath, "photo block stores its file path")

	filePath := *blocks[0].FilePath
	_, err = os.Stat(filePath)
	require.NoError(t, err, "uploaded file exists on disk")

	// The respond page offers the remove button for the saved photo.
	respondReq := httptest.NewRequest(http.MethodGet,
		fmt.Sprintf("/issues/%d/respond", issueID), nil)
	respondReq.AddCookie(session)
	respond := env.do(t, respondReq)
	require.Equal(t, http.StatusOK, respond.Code)
	assert.Contains(t, respond.Body.String(),
		fmt.Sprintf(`data-block-remove="%d"`, blocks[0].ID))

	deleteBlock := func(sess *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodDelete,
			fmt.Sprintf("/api/blocks/%d", blocks[0].ID), nil)
		req.AddCookie(sess)
		req.AddCookie(csrfCookie)
		req.Header.Set("X-CSRF-Token", csrfHeader)

		return env.do(t, req)
	}

	// Another member cannot delete someone else's photo, and the file stays.
	require.Equal(t, http.StatusForbidden, deleteBlock(otherSession).Code)
	_, err = os.Stat(filePath)
	require.NoError(t, err, "file survives a forbidden delete")

	// The owner can: the block row and the file both go away.
	require.Equal(t, http.StatusNoContent, deleteBlock(session).Code)

	blocks, err = env.store.ListBlocksByResponse(ctx, responseID)
	require.NoError(t, err)
	assert.Empty(t, blocks, "block row deleted")

	_, err = os.Stat(filePath)
	assert.True(t, os.IsNotExist(err), "uploaded file removed from disk")
}

// TestAnswerPhotoUploadLimits verifies multiple photos can be added to one
// answer and each media type caps at 100 per response.
func TestAnswerPhotoUploadLimits(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()

	member := env.createUser(t, "Zara", "zara@example.com")
	session := env.sessionCookie(t, member.ID)
	csrfCookie, csrfHeader := csrfPair()

	_, questionIDs := env.seedIssue(t, "collecting", 6, 2026, 1)

	responseID, err := env.store.CreateResponse(ctx, member.ID, questionIDs[0])
	require.NoError(t, err, "create response")

	png := []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D,
		0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1F, 0x15, 0xC4, 0x89, 0x00, 0x00, 0x00,
		0x0A, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9C, 0x63, 0x00, 0x01, 0x00, 0x00,
		0x05, 0x00, 0x01, 0x0D, 0x0A, 0x2D, 0xB4, 0x00, 0x00, 0x00, 0x00, 0x49,
		0x45, 0x4E, 0x44, 0xAE, 0x42, 0x60, 0x82,
	}

	upload := func(kind string) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		part, err := mw.CreateFormFile("media", "answer.png")
		require.NoError(t, err)
		_, err = part.Write(png)
		require.NoError(t, err)
		require.NoError(t, mw.WriteField("kind", kind))
		require.NoError(t, mw.Close())

		req := httptest.NewRequest(http.MethodPost,
			fmt.Sprintf("/api/responses/%d/blocks/upload", responseID), &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.AddCookie(session)
		req.AddCookie(csrfCookie)
		req.Header.Set("X-CSRF-Token", csrfHeader)

		return env.do(t, req)
	}

	// Several photos on one answer are fine.
	for i := 0; i < 3; i++ {
		rr := upload("photo")
		require.Equal(t, http.StatusCreated, rr.Code, "photo %d: %s", i+1, rr.Body.String())
	}

	// Pad to the 100-photo cap directly in the store (the limit check runs
	// before the file is read, so blocks without files are fine here).
	for i := 3; i < 100; i++ {
		_, err := env.store.CreateBlock(ctx, responseID, "photo", nil, nil, nil, nil, i)
		require.NoError(t, err)
	}

	over := upload("photo")
	require.Equal(t, http.StatusUnprocessableEntity, over.Code)
	assert.Contains(t, over.Body.String(), "Maximum of 100 photo uploads")

	// Recordings cap at 100 per type as well: 100 audio blocks fill it.
	for i := 0; i < 100; i++ {
		_, err := env.store.CreateBlock(ctx, responseID, "audio", nil, nil, nil, nil, 100+i)
		require.NoError(t, err)
	}

	overAudio := upload("audio")
	require.Equal(t, http.StatusUnprocessableEntity, overAudio.Code)
	assert.Contains(t, overAudio.Body.String(), "Maximum of 100 audio uploads")
}

// TestUploadServeRefusesDirectories verifies /uploads/ serves files but never
// lists a directory, which would expose every Loop's and every journal's
// upload names to any signed-in user.
func TestUploadServeRefusesDirectories(t *testing.T) {
	env := newIntegrationEnv(t)

	dir := filepath.Join(env.srv.config.UploadPath, "2026", "11")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	secretFile := filepath.Join(dir, "0123456789abcdef_secret.jpg")
	require.NoError(t, os.WriteFile(secretFile, []byte("jpeg"), 0o644))

	user := env.createUser(t, "Lia", "lia@example.com")
	session := env.sessionCookie(t, user.ID)

	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(session)

		return env.do(t, req)
	}

	for _, path := range []string{"/uploads/", "/uploads/2026/", "/uploads/2026/11/", "/uploads/2026/11"} {
		rr := get(path)
		assert.Equal(t, http.StatusNotFound, rr.Code, path)
		assert.NotContains(t, rr.Body.String(), "secret.jpg", path)
	}

	// An unreferenced file on disk is not served.
	assert.Equal(t, http.StatusNotFound,
		get("/uploads/2026/11/0123456789abcdef_secret.jpg").Code)

	// Once referenced by Lia's own ramble block, Lia can fetch it.
	dayID, err := env.store.EnsureRambleDay(context.Background(), user.ID, "2026-11-01")
	require.NoError(t, err)
	_, err = env.store.CreateRambleBlock(context.Background(), dayID, "photo", nil, &secretFile, nil)
	require.NoError(t, err)

	rr := get("/uploads/2026/11/0123456789abcdef_secret.jpg")
	assert.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, "jpeg", rr.Body.String())
	assert.Contains(t, rr.Header().Get("Cache-Control"), "private")
}

// TestPhotoCopies verifies resized photo copies: pages and ?w= fall back to
// the original until the background worker has made them, they are served
// under the original's authorisation (including public mementos), uploads
// get them upright, transparent and small photos never get them, and
// deleting a photo deletes them.
func TestPhotoCopies(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()

	writePhoto := func(name string, img image.Image, asPNG bool) string {
		path := filepath.Join(env.srv.config.UploadPath, "2026", "11", "0123456789abcdef_"+name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		var buf bytes.Buffer
		if asPNG {
			require.NoError(t, png.Encode(&buf, img))
		} else {
			require.NoError(t, jpeg.Encode(&buf, img, nil))
		}
		require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o644))
		return path
	}
	owner := env.createUser(t, "Lia", "lia@example.com")
	other := env.createUser(t, "Ravi", "ravi@example.com")
	session := env.sessionCookie(t, owner.ID)
	get := func(userID int64, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(env.sessionCookie(t, userID))
		return env.do(t, req)
	}
	size := func(rr *httptest.ResponseRecorder) image.Point {
		cfg, _, err := image.DecodeConfig(rr.Body)
		require.NoError(t, err)
		return image.Pt(cfg.Width, cfg.Height)
	}

	wide := writePhoto("wide.jpg", image.NewRGBA(image.Rect(0, 0, 3000, 2000)), false)
	dayID, err := env.store.EnsureRambleDay(ctx, owner.ID, "2026-11-01")
	require.NoError(t, err)
	_, err = env.store.CreateRambleBlock(ctx, dayID, "photo", nil, &wide, nil)
	require.NoError(t, err)
	const wideURL = "/uploads/2026/11/0123456789abcdef_wide.jpg"

	// Before any copies exist, ?w= serves the original, and the first render
	// (which only then queues the photo) offers the original alone.
	assert.Equal(t, image.Pt(3000, 2000), size(get(owner.ID, wideURL+"?w=1600")))
	p := env.srv.photoImage(wide)
	assert.Equal(t, wideURL, p.Src())
	assert.Empty(t, p.Srcset())
	assert.Empty(t, p.Placeholder)

	env.srv.waitForVariants()

	p = env.srv.photoImage(wide)
	assert.Equal(t, wideURL+"?w=1600", p.Src())
	assert.Equal(t, wideURL+"?w=800 800w, "+wideURL+"?w=1200 1200w, "+wideURL+"?w=1600 1600w, "+wideURL+" 3000w",
		p.Srcset(), "the original stays a candidate for slots no copy covers")
	assert.True(t, strings.HasPrefix(string(p.Placeholder), "data:image/jpeg;base64,"))

	for _, tc := range []struct {
		query string
		want  image.Point
	}{
		{"?w=1600", image.Pt(1600, 1067)},
		{"?w=1200", image.Pt(1200, 800)},
		{"?w=800", image.Pt(800, 533)},
		{"?w=24", image.Pt(24, 16)},
		{"?w=999", image.Pt(3000, 2000)}, // not an offered size
	} {
		rr := get(owner.ID, wideURL+tc.query)
		require.Equal(t, http.StatusOK, rr.Code, tc.query)
		// Smaller sizes are scaled from the 1600 copy, so a height can round
		// a pixel differently from the exact ratio.
		got := size(rr)
		assert.Equal(t, tc.want.X, got.X, tc.query)
		assert.InDelta(t, tc.want.Y, got.Y, 1, tc.query)
	}
	assert.Equal(t, http.StatusNotFound, get(other.ID, wideURL+"?w=1600").Code,
		"a copy must not bypass the original's authorisation")

	// Transparent and small photos are never copied: a JPEG copy would paint
	// transparency white, and a small one would only lose quality.
	transparent := writePhoto("clear.png", image.NewNRGBA(image.Rect(0, 0, 1200, 1200)), true)
	small := writePhoto("small.jpg", image.NewRGBA(image.Rect(0, 0, 600, 400)), false)
	// Uploads queue every photo, whatever its size.
	env.srv.queueVariants(transparent)
	env.srv.queueVariants(small)
	env.srv.waitForVariants()
	assert.Empty(t, env.srv.photoImage(transparent).Srcset())
	assert.Empty(t, env.srv.photoImage(small).Srcset())
	for _, path := range []string{transparent, small} {
		_, err := os.Stat(variantPath(env.srv.variantStem(path), placeholderSize))
		assert.True(t, os.IsNotExist(err), "no copies at all for %s", path)
	}

	// A public memento serves copies of its own photo to anonymous viewers.
	issueID, qIDs := env.seedIssue(t, "collecting", 5, 2026, 1)
	respID, err := env.store.CreateResponse(ctx, owner.ID, qIDs[0])
	require.NoError(t, err)
	_, err = env.store.CreateBlock(ctx, respID, "photo", nil, &wide, nil, nil, 0)
	require.NoError(t, err)

	// An uploaded photo gets upright copies without anyone viewing it, and
	// deleting it deletes them.
	up := uploadMultipartBlock(t, env, session, respID, "photo", "tall.jpg", "image/jpeg",
		jpegWithOrientation(t, 2000, 1000, 6))
	require.Equal(t, http.StatusCreated, up.Code, up.Body.String())
	env.srv.waitForVariants()
	blocks, err := env.store.ListBlocksByResponse(ctx, respID)
	require.NoError(t, err)
	require.Len(t, blocks, 2)
	uploaded := blocks[1]
	copy800 := variantPath(env.srv.variantStem(*uploaded.FilePath), 800)
	assert.Equal(t, image.Pt(400, 800), size(get(owner.ID, env.srv.uploadURL(*uploaded.FilePath)+"?w=800")))

	csrfCookie, csrfHeader := csrfPair()
	del := httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/blocks/%d", uploaded.ID), nil)
	del.AddCookie(session)
	del.AddCookie(csrfCookie)
	del.Header.Set("X-CSRF-Token", csrfHeader)
	require.Equal(t, http.StatusNoContent, env.do(t, del).Code)
	_, err = os.Stat(copy800)
	assert.True(t, os.IsNotExist(err), "deleting a photo deletes its copies")

	require.NoError(t, env.store.SubmitResponse(ctx, respID))
	require.NoError(t, env.store.PublishIssue(ctx, issueID))
	env.setPublicMementos(t, true)
	resp, err := env.store.GetResponseByID(ctx, respID)
	require.NoError(t, err)
	rr := env.do(t, httptest.NewRequest(http.MethodGet,
		env.srv.mementoFileURL(resp.ShareToken, wide)+"?w=800", nil))
	require.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, 800, size(rr).X)

	// A photo replaced in place, here with an older mtime as a restore from
	// backup would give it, never shows the previous photo's copies.
	writePhoto("wide.jpg", image.NewRGBA(image.Rect(0, 0, 1000, 2000)), false)
	older := time.Now().Add(-time.Hour)
	require.NoError(t, os.Chtimes(wide, older, older))
	assert.Equal(t, image.Pt(1000, 2000), size(get(owner.ID, wideURL+"?w=800")))
	assert.Equal(t, wideURL, env.srv.photoImage(wide).Src())
	env.srv.waitForVariants()
	assert.Equal(t, image.Pt(400, 800), size(get(owner.ID, wideURL+"?w=800")))

	// The copies are not uploads: the integrity check doesn't count them.
	report, err := env.store.CheckUploadIntegrity(ctx, env.srv.config.UploadPath)
	require.NoError(t, err)
	assert.Equal(t, 2, report.Orphaned, "only the two unreferenced test photos")
}

// TestResponsesAndEmailsHiddenFromMembers verifies members can't read
// answers before publication and never see other members' email addresses
// through the JSON APIs; admins still can.
func TestResponsesAndEmailsHiddenFromMembers(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()

	admin := env.createUserWithRole(t, "Ada", "ada-admin@example.com", "admin")
	member := env.createUser(t, "Mo", "mo-member@example.com")
	writer := env.createUser(t, "Wren", "wren-writer@example.com")

	collectingID, collectingQs := env.seedIssue(t, "collecting", 5, 2026, 1)
	publishedID, publishedQs := env.seedIssue(t, "published", 4, 2026, 1)

	for _, qID := range []int64{collectingQs[0], publishedQs[0]} {
		respID, err := env.store.CreateResponse(ctx, writer.ID, qID)
		require.NoError(t, err)
		require.NoError(t, env.store.SubmitResponse(ctx, respID))
	}

	get := func(userID int64, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(env.sessionCookie(t, userID))

		return env.do(t, req)
	}

	collecting := fmt.Sprintf("/api/issues/%d/responses", collectingID)
	assert.Equal(t, http.StatusNotFound, get(member.ID, collecting).Code,
		"members must not read answers before publication")
	assert.Equal(t, http.StatusOK, get(admin.ID, collecting).Code)

	paths := []string{
		fmt.Sprintf("/api/issues/%d/responses", publishedID),
		fmt.Sprintf("/api/issues/%d/progress", collectingID),
		"/api/users",
	}

	for _, path := range paths {
		rr := get(member.ID, path)
		require.Equal(t, http.StatusOK, rr.Code, path)
		assert.Contains(t, rr.Body.String(), "Wren", path)
		assert.NotContains(t, rr.Body.String(), "wren-writer@example.com", path)

		rr = get(admin.ID, path)
		require.Equal(t, http.StatusOK, rr.Code, path)
		assert.Contains(t, rr.Body.String(), "wren-writer@example.com", path)
	}
}

// TestExpiredLinkRedirectOmitsEmail verifies the expired-link redirect does
// not leak the user's email address into query parameters, logs, or Referers.
func TestExpiredLinkRedirectOmitsEmail(t *testing.T) {
	env := newIntegrationEnv(t)
	ctx := context.Background()

	user := env.createUser(t, "Amp", "a+b&error=x@example.com")

	raw, hash, err := auth.GenerateRandomToken(32)
	require.NoError(t, err)
	require.NoError(t, env.store.CreateAuthToken(
		ctx, user.ID, hash, "login", time.Now().Add(-time.Minute)))

	rr := env.do(t, httptest.NewRequest(http.MethodGet, "/auth/verify?token="+raw, nil))
	require.Equal(t, http.StatusSeeOther, rr.Code)

	loc, err := url.Parse(rr.Header().Get("Location"))
	require.NoError(t, err)
	assert.Empty(t, loc.Query().Get("email"), "expired redirect must not leak email in URL")
	assert.Equal(t, "1", loc.Query().Get("expired"))
	assert.Empty(t, loc.Query().Get("error"))
}
