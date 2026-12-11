package terminal

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxSnippetName    = 64
	maxSnippetCommand = 4096
	// MaxSnippetsPerAccount keeps one account from filling the database.
	MaxSnippetsPerAccount = 200
)

// Snippet is a saved command an account can paste into a terminal.
type Snippet struct {
	ID      int64
	Name    string
	Command string
}

// SnippetError reports a snippet that cannot be saved. Message is written
// for the person filling in the form.
type SnippetError struct {
	Field   string
	Message string
}

func (e *SnippetError) Error() string {
	return e.Field + ": " + e.Message
}

// Snippets stores saved commands per account.
type Snippets struct {
	DB  *sql.DB
	Now func() time.Time
}

// List returns the account's snippets in the order they were saved.
func (s *Snippets) List(ctx context.Context, accountID int64) ([]Snippet, error) {
	rows, err := s.DB.QueryContext(ctx,
		"SELECT id, name, command FROM terminal_snippets WHERE account_id = ? ORDER BY id", accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // rows.Err is checked below
	var list []Snippet
	for rows.Next() {
		var sn Snippet
		if err := rows.Scan(&sn.ID, &sn.Name, &sn.Command); err != nil {
			return nil, err
		}
		list = append(list, sn)
	}
	return list, rows.Err()
}

// Add saves a snippet for the account.
func (s *Snippets) Add(ctx context.Context, accountID int64, name, command string) (Snippet, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "" || utf8.RuneCountInString(name) > maxSnippetName:
		return Snippet{}, &SnippetError{Field: "name", Message: "Use a name of 1 to 64 characters."}
	case strings.ContainsAny(name, "\r\n"):
		return Snippet{}, &SnippetError{Field: "name", Message: "The name must fit on one line."}
	case strings.TrimSpace(command) == "" || len(command) > maxSnippetCommand:
		return Snippet{}, &SnippetError{Field: "command", Message: "Use a command of 1 to 4096 bytes."}
	case !utf8.ValidString(command):
		return Snippet{}, &SnippetError{Field: "command", Message: "The command is not valid text."}
	}

	// Counting and inserting in one transaction keeps two requests from
	// both slipping under the limit.
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return Snippet{}, err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM terminal_snippets WHERE account_id = ?", accountID).Scan(&count); err != nil {
		return Snippet{}, err
	}
	if count >= MaxSnippetsPerAccount {
		return Snippet{}, &SnippetError{Field: "name", Message: "This account already has 200 snippets. Delete one first."}
	}
	var id int64
	err = tx.QueryRowContext(ctx,
		"INSERT INTO terminal_snippets (account_id, name, command, created_at) VALUES (?, ?, ?, ?) RETURNING id",
		accountID, name, command, s.Now().Unix()).Scan(&id)
	if err != nil {
		return Snippet{}, err
	}
	return Snippet{ID: id, Name: name, Command: command}, tx.Commit()
}

// ErrSnippetNotFound means the snippet does not exist or belongs to another
// account.
var ErrSnippetNotFound = errors.New("snippet not found")

// Delete removes one of the account's snippets.
func (s *Snippets) Delete(ctx context.Context, accountID, id int64) error {
	res, err := s.DB.ExecContext(ctx, "DELETE FROM terminal_snippets WHERE id = ? AND account_id = ?", id, accountID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrSnippetNotFound
	}
	return err
}
