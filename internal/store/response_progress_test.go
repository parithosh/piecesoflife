package store

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSubmissionProgressCountsAdminsByDefault locks in the "Pallu" product
// decision: admins count toward the progress denominator by default, and are
// left out only when the issue's count_admin_in flag is switched off. The
// roster always lists everyone, with admins sorted last.
func TestSubmissionProgressCountsAdminsByDefault(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	now := time.Now().UTC()
	issueID, err := st.CreateIssue(ctx, 1, nil, int(now.Month()), now.Year(),
		now, now.Add(7*24*time.Hour))
	require.NoError(t, err)
	require.NoError(t, st.SetIssueStatus(ctx, issueID, "collecting"))

	questionID, err := st.CreateQuestion(ctx, issueID, "What should we remember?",
		nil, "bank", nil, 0)
	require.NoError(t, err)

	memberID := seedUser(t, st, "friend", "friend@example.com")

	adminID, err := st.CreateUser(ctx, "Pari", "admin@example.com")
	require.NoError(t, err)
	err = st.CreateMembership(ctx, 1, adminID, "admin")
	require.NoError(t, err)

	// Only the admin submits an answer; the member hasn't responded.
	adminResp, err := st.CreateResponse(ctx, adminID, questionID)
	require.NoError(t, err)
	require.NoError(t, st.SubmitResponse(ctx, adminResp))

	// Default: admin included in the counts, shown in the roster last.
	prog, err := st.GetSubmissionProgress(ctx, issueID)
	require.NoError(t, err)
	assert.True(t, prog.CountAdminIn)
	assert.Equal(t, 2, prog.TotalMembers, "denominator includes the admin")
	assert.Equal(t, 1, prog.Responded, "admin's submission is counted")
	require.Len(t, prog.Members, 2, "roster lists everyone")
	assert.Equal(t, memberID, prog.Members[0].User.ID, "non-admins sort first")
	assert.Equal(t, adminID, prog.Members[1].User.ID, "admins sort last")

	// Opt the admin out: denominator and responded count shrink by one.
	require.NoError(t, st.SetIssueCountAdminIn(ctx, issueID, false))

	prog, err = st.GetSubmissionProgress(ctx, issueID)
	require.NoError(t, err)
	assert.False(t, prog.CountAdminIn)
	assert.Equal(t, 1, prog.TotalMembers, "admin left out of denominator")
	assert.Equal(t, 0, prog.Responded, "admin's submission no longer counts")
}

// TestGetIssueCloth pins what the colophon and the public seal may show: only
// submitted answers with content to circle-wide questions, sorted so that a
// row's place never tells who it is.
func TestGetIssueCloth(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	now := time.Now().UTC()
	issueID, err := st.CreateIssue(ctx, 1, nil, 5, 2026, now, now.Add(time.Hour))
	require.NoError(t, err)

	questions := make([]int64, 4)
	for i := range questions {
		questions[i], err = st.CreateQuestion(ctx, issueID, "Q", nil, "bank", nil, i)
		require.NoError(t, err)
	}

	// One answer, two answers, a draft only.
	ana := seedUser(t, st, "ana", "ana@example.com")
	ben := seedUser(t, st, "ben", "ben@example.com")
	cat := seedUser(t, st, "cat", "cat@example.com")

	// Question 4 is ana's hot seat; nobody answers question 3.
	_, err = st.write.ExecContext(ctx,
		"UPDATE questions SET target_user_id = ? WHERE id = ?", ana, questions[3])
	require.NoError(t, err)

	answer := func(userID, questionID int64, draft bool, blocks ...[2]string) {
		res, err := st.write.ExecContext(ctx,
			`INSERT INTO responses (user_id, question_id, is_draft, share_token)
			 VALUES (?, ?, ?, hex(randomblob(8)))`, userID, questionID, draft)
		require.NoError(t, err)
		id, err := res.LastInsertId()
		require.NoError(t, err)

		for _, b := range blocks {
			column := "file_path"
			if b[0] == "text" {
				column = "content"
			}
			_, err := st.write.ExecContext(ctx,
				"INSERT INTO response_blocks (response_id, type, "+column+") VALUES (?, ?, ?)",
				id, b[0], b[1])
			require.NoError(t, err)
		}
	}

	answer(ana, questions[0], false, [2]string{"text", " \n\t"})
	answer(ana, questions[1], false, [2]string{"audio", "a.webm"}, [2]string{"text", "hi"})
	answer(ana, questions[3], false, [2]string{"text", "hot"})
	answer(ben, questions[0], false, [2]string{"text", "hi"}, [2]string{"photo", "b.jpg"})
	answer(ben, questions[1], false, [2]string{"text", "hi"})
	answer(ben, questions[2], false)
	answer(cat, questions[0], true, [2]string{"text", "unsent"})

	cloth, err := st.GetIssueCloth(ctx, issueID)
	require.NoError(t, err)
	assert.Equal(t, [][]int{
		{ClothPhoto, ClothWords},
		{ClothSkipped, ClothRecording},
	}, cloth)
}
