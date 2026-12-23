package store

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ErrVersionConflict indicates an optimistic concurrency conflict during autosave.
var ErrVersionConflict = errors.New("version conflict")

// Response represents a user's answer to a question.
type Response struct {
	ID         int64     `json:"id"`
	UserID     int64     `json:"user_id"`
	QuestionID int64     `json:"question_id"`
	IsDraft    bool      `json:"is_draft"`
	Version    int       `json:"version"`
	ShareToken string    `json:"share_token"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// ResponseBlock represents an ordered content block within a response.
type ResponseBlock struct {
	ID         int64     `json:"id"`
	ResponseID int64     `json:"response_id"`
	Type       string    `json:"type"`
	Content    *string   `json:"content"`
	FilePath   *string   `json:"file_path"`
	Caption    *string   `json:"caption"`
	IsCovered  bool      `json:"is_covered"`
	CoverNote  *string   `json:"cover_note"`
	LinkURL    *string   `json:"link_url"`
	SortOrder  int       `json:"sort_order"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// ResponseWithBlocks combines a response with its content blocks and author.
type ResponseWithBlocks struct {
	Response Response        `json:"response"`
	Blocks   []ResponseBlock `json:"blocks"`
	User     User            `json:"user"`
}

// SubmissionProgress tracks which members have responded to an issue.
//
// Admins are excluded from TotalMembers/Responded by default so the ratio
// reflects the friends/family the round is actually waiting on. When the
// issue's CountAdminIn flag is set, admins are folded back into the counts.
// Members always lists everyone (including admins) for the roster display.
type SubmissionProgress struct {
	TotalMembers int              `json:"total_members"`
	Responded    int              `json:"responded"`
	CountAdminIn bool             `json:"count_admin_in"`
	Members      []MemberProgress `json:"members"`
}

// MemberProgress tracks whether an individual member has responded.
type MemberProgress struct {
	User      GroupMember `json:"user"`
	Responded bool        `json:"responded"`
}

// newShareToken returns an unguessable token for a response's memento URL.
func newShareToken() (string, error) {
	tokenBytes := make([]byte, 16)
	if _, err := rand.Read(tokenBytes); err != nil {
		return "", fmt.Errorf("generating share token: %w", err)
	}

	return hex.EncodeToString(tokenBytes), nil
}

// ErrAnsweredTogether is returned by CreateResponse for a question its
// member answers together with another: the answer belongs to the primary.
var ErrAnsweredTogether = errors.New("question is answered together with another")

// CreateResponse inserts a new draft response and returns its ID.
func (s *Store) CreateResponse(
	ctx context.Context, userID, questionID int64,
) (int64, error) {
	shareToken, err := newShareToken()
	if err != nil {
		return 0, err
	}

	// The joined check is part of the insert, so a question joined by a
	// concurrent request can never gain a second answer.
	result, err := s.write.ExecContext(ctx,
		`INSERT INTO responses (user_id, question_id, share_token)
		 SELECT ?, id, ? FROM questions WHERE id = ? AND answered_with IS NULL`,
		userID, shareToken, questionID,
	)
	if err != nil {
		return 0, fmt.Errorf("creating response: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil {
		return 0, fmt.Errorf("creating response: %w", err)
	} else if n == 0 {
		var exists bool
		if err := s.write.QueryRowContext(ctx,
			"SELECT EXISTS (SELECT 1 FROM questions WHERE id = ?)", questionID,
		).Scan(&exists); err != nil {
			return 0, fmt.Errorf("creating response: %w", err)
		}
		if !exists {
			return 0, fmt.Errorf("creating response: question %d: %w", questionID, sql.ErrNoRows)
		}
		return 0, ErrAnsweredTogether
	}

	id, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("getting new response id: %w", err)
	}

	return id, nil
}

// GetResponseByID returns a response by its database ID.
func (s *Store) GetResponseByID(
	ctx context.Context, id int64,
) (*Response, error) {
	var r Response

	err := s.read.QueryRowContext(ctx,
		`SELECT id, user_id, question_id, is_draft, version,
		        share_token, created_at, updated_at
		 FROM responses WHERE id = ?`, id,
	).Scan(&r.ID, &r.UserID, &r.QuestionID, &r.IsDraft,
		&r.Version, &r.ShareToken, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("getting response %d: %w", id, err)
	}

	return &r, nil
}

// GetResponseByShareToken returns a response by its unguessable public share token.
func (s *Store) GetResponseByShareToken(
	ctx context.Context, shareToken string,
) (*Response, error) {
	if shareToken == "" {
		return nil, sql.ErrNoRows
	}

	var r Response

	err := s.read.QueryRowContext(ctx,
		`SELECT id, user_id, question_id, is_draft, version,
		        share_token, created_at, updated_at
		 FROM responses WHERE share_token = ?`, shareToken,
	).Scan(&r.ID, &r.UserID, &r.QuestionID, &r.IsDraft,
		&r.Version, &r.ShareToken, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("getting response by share token: %w", err)
	}

	return &r, nil
}

// GetUserResponse returns a user's response to a specific question.
func (s *Store) GetUserResponse(
	ctx context.Context, userID, questionID int64,
) (*Response, error) {
	var r Response

	err := s.read.QueryRowContext(ctx,
		`SELECT id, user_id, question_id, is_draft, version,
		        share_token, created_at, updated_at
		 FROM responses WHERE user_id = ? AND question_id = ?`,
		userID, questionID,
	).Scan(&r.ID, &r.UserID, &r.QuestionID, &r.IsDraft,
		&r.Version, &r.ShareToken, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("getting user response: %w", err)
	}

	return &r, nil
}

// DeleteResponse removes a response by ID.
func (s *Store) DeleteResponse(ctx context.Context, id int64) error {
	_, err := s.write.ExecContext(ctx,
		"DELETE FROM responses WHERE id = ?", id,
	)
	if err != nil {
		return fmt.Errorf("deleting response %d: %w", id, err)
	}

	return nil
}

// SubmitResponse marks a response as submitted (not draft).
func (s *Store) SubmitResponse(ctx context.Context, id int64) error {
	_, err := s.write.ExecContext(ctx,
		`UPDATE responses SET is_draft = 0,
		 updated_at = CURRENT_TIMESTAMP WHERE id = ?`, id,
	)
	if err != nil {
		return fmt.Errorf("submitting response %d: %w", id, err)
	}

	return nil
}

// AutosaveResponse replaces the response's text blocks under optimistic
// concurrency control. Photo and link blocks are NOT touched — those are
// managed exclusively through the /blocks endpoints, and an autosave round
// trip would otherwise wipe them. New text blocks are appended after any
// existing non-text blocks; user-driven reordering happens through the
// reorder endpoint.
//
// Returns the new version number, or (currentVersion, ErrVersionConflict)
// when the optimistic check fails.
func (s *Store) AutosaveResponse(
	ctx context.Context,
	id int64, expectedVersion int, blocks []ResponseBlock,
) (int, error) {
	tx, err := s.write.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("beginning autosave transaction: %w", err)
	}

	defer tx.Rollback()

	var currentVersion int

	err = tx.QueryRowContext(ctx,
		"SELECT version FROM responses WHERE id = ?", id,
	).Scan(&currentVersion)
	if err != nil {
		return 0, fmt.Errorf("checking response version: %w", err)
	}

	if currentVersion != expectedVersion {
		return currentVersion, ErrVersionConflict
	}

	if _, err := tx.ExecContext(ctx,
		"DELETE FROM response_blocks WHERE response_id = ? AND type = 'text'", id,
	); err != nil {
		return 0, fmt.Errorf("deleting existing text blocks: %w", err)
	}

	// Insert new text blocks after any surviving non-text blocks so
	// sort_orders never collide. -1 ensures the first inserted block lands
	// at 0 when no non-text blocks remain.
	var maxSort sql.NullInt64
	if err := tx.QueryRowContext(ctx,
		"SELECT MAX(sort_order) FROM response_blocks WHERE response_id = ?", id,
	).Scan(&maxSort); err != nil {
		return 0, fmt.Errorf("finding max sort order: %w", err)
	}

	nextSort := int64(-1)
	if maxSort.Valid {
		nextSort = maxSort.Int64
	}

	for i, b := range blocks {
		if b.Type != "" && b.Type != "text" {
			// Defence in depth — the handler already rejects these.
			continue
		}

		if _, err := tx.ExecContext(ctx,
			`INSERT INTO response_blocks
			 (response_id, type, content, file_path, caption, link_url, sort_order)
			 VALUES (?, 'text', ?, NULL, NULL, NULL, ?)`,
			id, b.Content, nextSort+1+int64(i),
		); err != nil {
			return 0, fmt.Errorf("inserting text block %d: %w", i, err)
		}
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE responses SET version = version + 1,
		 updated_at = CURRENT_TIMESTAMP WHERE id = ?`, id,
	); err != nil {
		return 0, fmt.Errorf("incrementing version: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("committing autosave: %w", err)
	}

	return currentVersion + 1, nil
}

// ListPhotosForIssue returns up to `limit` photo file paths from submitted
// responses for an issue, newest first. Used by the archive collage thumbnail.
func (s *Store) ListPhotosForIssue(
	ctx context.Context, issueID int64, limit int,
) ([]string, error) {
	rows, err := s.read.QueryContext(ctx,
		`SELECT rb.file_path
		 FROM response_blocks rb
		 JOIN responses r ON rb.response_id = r.id
		 JOIN questions q ON r.question_id = q.id
		 WHERE q.issue_id = ? AND r.is_draft = 0
		       AND rb.type = 'photo' AND rb.file_path IS NOT NULL
		 ORDER BY rb.created_at DESC
		 LIMIT ?`, issueID, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("listing photos for issue %d: %w", issueID, err)
	}
	defer rows.Close()

	paths := make([]string, 0, limit)

	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("scanning photo path: %w", err)
		}
		paths = append(paths, p)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating photos: %w", err)
	}

	return paths, nil
}

// ListUncoveredPhotosForIssue returns archive-safe photo previews. Covered
// photos remain part of the issue and its counts, but never become unsolicited
// cover art.
func (s *Store) ListUncoveredPhotosForIssue(
	ctx context.Context, issueID int64, limit int,
) ([]string, error) {
	rows, err := s.read.QueryContext(ctx,
		`SELECT rb.file_path
		 FROM response_blocks rb
		 JOIN responses r ON rb.response_id = r.id
		 JOIN questions q ON r.question_id = q.id
		 WHERE q.issue_id = ? AND r.is_draft = 0
		       AND rb.type = 'photo' AND rb.file_path IS NOT NULL
		       AND rb.is_covered = FALSE
		 ORDER BY rb.created_at DESC
		 LIMIT ?`, issueID, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("listing uncovered photos for issue %d: %w", issueID, err)
	}
	defer rows.Close()

	paths := make([]string, 0, limit)
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("scanning uncovered photo path: %w", err)
		}
		paths = append(paths, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating uncovered photos: %w", err)
	}

	return paths, nil
}

// ListResponsesByIssue returns submitted responses for an issue.
func (s *Store) ListResponsesByIssue(
	ctx context.Context, issueID int64, onlySubmitted bool,
) ([]Response, error) {
	query := `SELECT r.id, r.user_id, r.question_id, r.is_draft,
	                  r.version, r.share_token, r.created_at, r.updated_at
	           FROM responses r
	           JOIN questions q ON r.question_id = q.id
	           WHERE q.issue_id = ?`

	if onlySubmitted {
		query += " AND r.is_draft = 0"
	}

	query += " ORDER BY q.sort_order, r.user_id"

	rows, err := s.read.QueryContext(ctx, query, issueID)
	if err != nil {
		return nil, fmt.Errorf("listing responses for issue %d: %w", issueID, err)
	}

	defer rows.Close()

	var responses []Response

	for rows.Next() {
		var r Response

		err := rows.Scan(&r.ID, &r.UserID, &r.QuestionID, &r.IsDraft,
			&r.Version, &r.ShareToken, &r.CreatedAt, &r.UpdatedAt)
		if err != nil {
			return nil, fmt.Errorf("scanning response: %w", err)
		}

		responses = append(responses, r)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating responses: %w", err)
	}

	if responses == nil {
		responses = make([]Response, 0)
	}

	return responses, nil
}

// ListUserResponsesForIssue returns all responses by a user for an issue.
func (s *Store) ListUserResponsesForIssue(
	ctx context.Context, userID, issueID int64,
) ([]Response, error) {
	rows, err := s.read.QueryContext(ctx,
		`SELECT r.id, r.user_id, r.question_id, r.is_draft,
		        r.version, r.share_token, r.created_at, r.updated_at
		 FROM responses r
		 JOIN questions q ON r.question_id = q.id
		 WHERE q.issue_id = ? AND r.user_id = ?
		 ORDER BY q.sort_order`,
		issueID, userID,
	)
	if err != nil {
		return nil, fmt.Errorf("listing user responses: %w", err)
	}

	defer rows.Close()

	var responses []Response

	for rows.Next() {
		var r Response

		err := rows.Scan(&r.ID, &r.UserID, &r.QuestionID, &r.IsDraft,
			&r.Version, &r.ShareToken, &r.CreatedAt, &r.UpdatedAt)
		if err != nil {
			return nil, fmt.Errorf("scanning user response: %w", err)
		}

		responses = append(responses, r)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating user responses: %w", err)
	}

	if responses == nil {
		responses = make([]Response, 0)
	}

	return responses, nil
}

// GetSubmissionProgress returns who has responded to an issue.
//
// The returned Members roster includes everyone (admins too), but admins are
// only counted toward TotalMembers/Responded when the issue's count_admin_in
// flag is set. Admin rows sort last so the roster leads with the members the
// round is waiting on.
func (s *Store) GetSubmissionProgress(
	ctx context.Context, issueID int64,
) (*SubmissionProgress, error) {
	var countAdminIn bool
	if err := s.read.QueryRowContext(ctx,
		"SELECT count_admin_in FROM issues WHERE id = ?", issueID,
	).Scan(&countAdminIn); err != nil {
		return nil, fmt.Errorf("getting count_admin_in for issue %d: %w", issueID, err)
	}

	rows, err := s.read.QueryContext(ctx,
		`SELECT u.id, u.name, u.email, u.avatar_url, u.bio,
		        (m.is_active AND u.is_active), u.is_instance_admin,
		        u.last_group_id, u.created_at,
		        m.role, m.is_active, m.created_at,
		        EXISTS(
		            SELECT 1 FROM responses r
		            JOIN questions q ON r.question_id = q.id
		            WHERE q.issue_id = ? AND r.user_id = u.id
		            AND r.is_draft = 0
		        ) AS responded
		 FROM memberships m
		 JOIN users u ON u.id = m.user_id
		 WHERE m.group_id = (SELECT group_id FROM issues WHERE id = ?)
		   AND m.is_active = 1 AND u.is_active = 1
		 ORDER BY (m.role = 'admin'), u.name`,
		issueID, issueID,
	)
	if err != nil {
		return nil, fmt.Errorf("getting submission progress: %w", err)
	}

	defer rows.Close()

	progress := &SubmissionProgress{
		CountAdminIn: countAdminIn,
		Members:      make([]MemberProgress, 0),
	}

	for rows.Next() {
		var mp MemberProgress

		err := rows.Scan(&mp.User.ID, &mp.User.Name, &mp.User.Email,
			&mp.User.AvatarURL, &mp.User.Bio, &mp.User.User.IsActive,
			&mp.User.IsInstanceAdmin, &mp.User.LastGroupID,
			&mp.User.User.CreatedAt, &mp.User.Role, &mp.User.MemberActive,
			&mp.User.JoinedAt, &mp.Responded)
		if err != nil {
			return nil, fmt.Errorf("scanning member progress: %w", err)
		}

		progress.Members = append(progress.Members, mp)

		// Admins only count toward the ratio when the round opts them in.
		if mp.User.Role != "admin" || countAdminIn {
			progress.TotalMembers++

			if mp.Responded {
				progress.Responded++
			}
		}
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating member progress: %w", err)
	}

	return progress, nil
}

// SetIssueCountAdminIn toggles whether admins are folded into an issue's
// progress denominator.
func (s *Store) SetIssueCountAdminIn(
	ctx context.Context, issueID int64, on bool,
) error {
	_, err := s.write.ExecContext(ctx,
		"UPDATE issues SET count_admin_in = ? WHERE id = ?", on, issueID,
	)
	if err != nil {
		return fmt.Errorf("setting count_admin_in for issue %d: %w", issueID, err)
	}

	return nil
}

// CountBlocksForResponseType counts blocks of a given type in a response.
func (s *Store) CountBlocksForResponseType(
	ctx context.Context, responseID int64, blockType string,
) (int, error) {
	var count int

	err := s.read.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM response_blocks
		 WHERE response_id = ? AND type = ?`, responseID, blockType,
	).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("counting %s blocks: %w", blockType, err)
	}

	return count, nil
}

// CreateBlock inserts a new content block for a response.
func (s *Store) CreateBlock(
	ctx context.Context,
	responseID int64, blockType string,
	content, filePath, caption, linkURL *string,
	sortOrder int,
) (int64, error) {
	result, err := s.write.ExecContext(ctx,
		`INSERT INTO response_blocks
		 (response_id, type, content, file_path, caption, link_url, sort_order)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		responseID, blockType, content, filePath, caption, linkURL, sortOrder,
	)
	if err != nil {
		return 0, fmt.Errorf("creating block: %w", err)
	}

	id, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("getting new block id: %w", err)
	}

	return id, nil
}

// GetBlockByID returns a response block by its database ID.
func (s *Store) GetBlockByID(
	ctx context.Context, id int64,
) (*ResponseBlock, error) {
	var b ResponseBlock

	err := s.read.QueryRowContext(ctx,
		`SELECT id, response_id, type, content, file_path, caption,
		        is_covered, cover_note, link_url, sort_order, created_at, updated_at
		 FROM response_blocks WHERE id = ?`, id,
	).Scan(&b.ID, &b.ResponseID, &b.Type, &b.Content,
		&b.FilePath, &b.Caption, &b.IsCovered, &b.CoverNote, &b.LinkURL,
		&b.SortOrder, &b.CreatedAt, &b.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("getting block %d: %w", id, err)
	}

	return &b, nil
}

// ListBlocksByResponse returns all blocks for a response in order.
func (s *Store) ListBlocksByResponse(
	ctx context.Context, responseID int64,
) ([]ResponseBlock, error) {
	rows, err := s.read.QueryContext(ctx,
		`SELECT id, response_id, type, content, file_path, caption,
		        is_covered, cover_note, link_url, sort_order, created_at, updated_at
		 FROM response_blocks WHERE response_id = ?
		 ORDER BY sort_order`, responseID,
	)
	if err != nil {
		return nil, fmt.Errorf("listing blocks for response %d: %w", responseID, err)
	}

	defer rows.Close()

	var blocks []ResponseBlock

	for rows.Next() {
		var b ResponseBlock

		err := rows.Scan(&b.ID, &b.ResponseID, &b.Type, &b.Content,
			&b.FilePath, &b.Caption, &b.IsCovered, &b.CoverNote, &b.LinkURL,
			&b.SortOrder, &b.CreatedAt, &b.UpdatedAt)
		if err != nil {
			return nil, fmt.Errorf("scanning block: %w", err)
		}

		blocks = append(blocks, b)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating blocks: %w", err)
	}

	if blocks == nil {
		blocks = make([]ResponseBlock, 0)
	}

	return blocks, nil
}

// UpdateBlock modifies a block's content and caption.
func (s *Store) UpdateBlock(
	ctx context.Context, id int64, content, caption *string,
) error {
	_, err := s.write.ExecContext(ctx,
		`UPDATE response_blocks SET content = ?, caption = ?,
		 updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		content, caption, id,
	)
	if err != nil {
		return fmt.Errorf("updating block %d: %w", id, err)
	}

	return nil
}

// UpdateBlockCover changes a photo's viewer-controlled cover metadata.
// Ownership and edit-window checks live in the handler.
func (s *Store) UpdateBlockCover(
	ctx context.Context, id int64, isCovered bool, coverNote *string,
) error {
	_, err := s.write.ExecContext(ctx,
		`UPDATE response_blocks SET is_covered = ?, cover_note = ?,
		 updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		isCovered, coverNote, id,
	)
	if err != nil {
		return fmt.Errorf("updating block %d cover: %w", id, err)
	}

	return nil
}

// DeleteBlock removes a response block by ID.
func (s *Store) DeleteBlock(ctx context.Context, id int64) error {
	_, err := s.write.ExecContext(ctx,
		"DELETE FROM response_blocks WHERE id = ?", id,
	)
	if err != nil {
		return fmt.Errorf("deleting block %d: %w", id, err)
	}

	return nil
}

// ReorderBlocks updates sort_order for blocks in a response.
func (s *Store) ReorderBlocks(
	ctx context.Context, responseID int64, orderedIDs []int64,
) error {
	tx, err := s.write.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning block reorder transaction: %w", err)
	}

	defer tx.Rollback()

	for i, id := range orderedIDs {
		if _, err := tx.ExecContext(ctx,
			`UPDATE response_blocks SET sort_order = ?,
			 updated_at = CURRENT_TIMESTAMP
			 WHERE id = ? AND response_id = ?`,
			i, id, responseID,
		); err != nil {
			return fmt.Errorf("updating block sort order %d: %w", id, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing block reorder: %w", err)
	}

	return nil
}

// Kinds of answer in an issue's cloth, richest last: an answer with several
// kinds of block counts as the highest.
const (
	ClothSkipped = iota
	ClothWords
	ClothPhoto
	ClothRecording
)

// GetIssueCloth returns an issue's submitted answers as a grid: one row per
// member who answered, one kind per circle-wide question that got an answer.
// Hot-seat questions stay out, since a gap there would point at one person.
//
// Rows are sorted fullest first and carry no names, so their order says
// nothing about who is who.
func (s *Store) GetIssueCloth(ctx context.Context, issueID int64) ([][]int, error) {
	// The WHERE clause mirrors HasAnswerContent.
	rows, err := s.read.QueryContext(ctx,
		`SELECT r.user_id, q.id,
		        MAX(CASE rb.type WHEN 'audio' THEN ? WHEN 'video' THEN ?
		                         WHEN 'photo' THEN ? ELSE ? END)
		 FROM responses r
		 JOIN questions q ON q.id = r.question_id
		 JOIN response_blocks rb ON rb.response_id = r.id
		 WHERE q.issue_id = ? AND q.target_user_id IS NULL AND r.is_draft = 0
		   AND CASE rb.type
		         WHEN 'text' THEN TRIM(COALESCE(rb.content, ''), char(9, 10, 13, 32)) <> ''
		         WHEN 'link' THEN COALESCE(rb.link_url, '') <> ''
		         ELSE COALESCE(rb.file_path, '') <> ''
		       END
		 GROUP BY r.user_id, q.id
		 ORDER BY q.sort_order, q.id`,
		ClothRecording, ClothRecording, ClothPhoto, ClothWords, issueID,
	)
	if err != nil {
		return nil, fmt.Errorf("getting cloth of issue %d: %w", issueID, err)
	}

	defer rows.Close()

	column := make(map[int64]int, 8)
	byMember := make(map[int64]map[int]int, 8)

	for rows.Next() {
		var userID, questionID int64
		var kind int

		if err := rows.Scan(&userID, &questionID, &kind); err != nil {
			return nil, fmt.Errorf("scanning cloth answer: %w", err)
		}

		if _, seen := column[questionID]; !seen {
			column[questionID] = len(column)
		}

		if byMember[userID] == nil {
			byMember[userID] = make(map[int]int, 8)
		}

		byMember[userID][column[questionID]] = kind
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating cloth answers: %w", err)
	}

	cloth := make([][]int, 0, len(byMember))

	for _, kinds := range byMember {
		row := make([]int, len(column))
		for c, kind := range kinds {
			row[c] = kind
		}

		cloth = append(cloth, row)
	}

	answered := func(row []int) int {
		n := 0
		for _, kind := range row {
			if kind != ClothSkipped {
				n++
			}
		}

		return n
	}

	slices.SortFunc(cloth, func(a, b []int) int {
		return cmp.Or(cmp.Compare(answered(b), answered(a)), slices.Compare(b, a))
	})

	return cloth, nil
}

// HasAnswerContent reports whether a response's blocks hold anything a reader
// would see — non-empty text, media, or a link. The one definition of an
// answered prompt: the respond ledger, the published hot seat, and
// AnswerTogether all use it.
func HasAnswerContent(blocks []ResponseBlock) bool {
	for i := range blocks {
		b := blocks[i]
		switch b.Type {
		case "text":
			if b.Content != nil && strings.TrimSpace(*b.Content) != "" {
				return true
			}
		case "photo", "audio", "video":
			if b.FilePath != nil && *b.FilePath != "" {
				return true
			}
		case "link":
			if b.LinkURL != nil && *b.LinkURL != "" {
				return true
			}
		}
	}

	return false
}
