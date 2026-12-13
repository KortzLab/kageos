package auth

import (
	"errors"
	"testing"
	"time"
)

func TestRoleDefaults(t *testing.T) {
	admin, operator, viewer := Defaults(RoleAdmin), Defaults(RoleOperator), Defaults(RoleViewer)
	if !admin.Can(ModAccounts, Write) || !operator.Can(ModServices, Write) || operator.Can(ModAccounts, Read) {
		t.Errorf("admin %v, operator %v", admin, operator)
	}
	if viewer.Can(ModFiles, Write) || !viewer.Can(ModFiles, Read) || viewer.Can(ModTerminal, Read) || viewer.Can(ModDatabases, Read) {
		t.Errorf("viewer %v", viewer)
	}
	// Admins keep account management whatever their changes say.
	if p := Effective(RoleAdmin, map[Module]Level{ModAccounts: None, ModFiles: Read}); !p.Can(ModAccounts, Write) || p.Can(ModFiles, Write) {
		t.Errorf("admin with changes %v", p)
	}
}

// invite invites someone and completes their enrolment, returning the
// TOTP secret and a signed-in session token.
func (f *fixture) invite(t *testing.T, username, role string, changes map[Module]Level) (secret, token string) {
	t.Helper()
	invitation, _, err := f.svc.Invite(f.ctx, InviteInput{Username: username, LinuxUser: "alice", Role: role, Changes: changes, By: 1})
	if err != nil {
		t.Fatalf("Invite() error = %v", err)
	}
	e, err := f.svc.StartEnrolment(f.ctx, invitation)
	if err != nil {
		t.Fatalf("StartEnrolment() error = %v", err)
	}
	if e.Username != username || e.Role != role {
		t.Errorf("enrolment = %+v", e)
	}
	token, codes, name, err := f.svc.CompleteEnrolment(f.ctx, EnrolInput{
		Token: invitation, Password: "another long password", Code: f.code(t, e.TOTPSecret), IdleTimeout: 30 * time.Minute,
	}, f.client)
	if err != nil || len(codes) != recoveryCodeCount || name != username {
		t.Fatalf("CompleteEnrolment() = %d codes, %q, %v", len(codes), name, err)
	}
	if _, _, _, err := f.svc.CompleteEnrolment(f.ctx, EnrolInput{Token: invitation, Password: "another long password", Code: "000000"}, f.client); !errors.Is(err, ErrNoInvitation) {
		t.Errorf("a used invitation worked again: %v", err)
	}
	return e.TOTPSecret, token
}

func TestInviteAndEnrol(t *testing.T) {
	f := newFixture(t)
	f.setUp(t)
	_, token := f.invite(t, "bob", RoleViewer, map[Module]Level{ModFiles: None})

	sess, err := f.svc.Authenticate(f.ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if sess.Role != RoleViewer || sess.LinuxUser != "alice" || sess.IdleTimeout != 30*time.Minute {
		t.Errorf("session = %+v", sess)
	}
	if sess.Permissions.Can(ModFiles, Read) || !sess.Permissions.Can(ModServices, Read) || sess.Permissions.Can(ModServices, Write) {
		t.Errorf("permissions = %v", sess.Permissions)
	}

	var verr *ValidationError
	if _, _, err := f.svc.Invite(f.ctx, InviteInput{Username: "bob", LinuxUser: "alice", Role: RoleViewer}); !errors.As(err, &verr) || verr.Field != "username" {
		t.Errorf("inviting a taken username: %v", err)
	}
	for _, bad := range []InviteInput{
		{Username: "carol", LinuxUser: "alice", Role: "superuser"},
		{Username: "carol", LinuxUser: "nobody-here", Role: RoleViewer},
		{Username: "carol", LinuxUser: "alice", Role: RoleViewer, Changes: map[Module]Level{ModTerminal: Read}},
		{Username: "Carol", LinuxUser: "alice", Role: RoleViewer},
	} {
		if _, _, err := f.svc.Invite(f.ctx, bad); !errors.As(err, &verr) {
			t.Errorf("Invite(%+v) error = %v", bad, err)
		}
	}

	// Invitations expire, and then free their username.
	expired, _, err := f.svc.Invite(f.ctx, InviteInput{Username: "dave", LinuxUser: "alice", Role: RoleOperator})
	if err != nil {
		t.Fatal(err)
	}
	if list, _ := f.svc.Invitations(f.ctx); len(list) != 1 || list[0].Username != "dave" {
		t.Errorf("Invitations() = %+v", list)
	}
	f.clock.advance(InvitationLifetime)
	if _, err := f.svc.StartEnrolment(f.ctx, expired); !errors.Is(err, ErrNoInvitation) {
		t.Errorf("an expired invitation worked: %v", err)
	}
	if _, _, err := f.svc.Invite(f.ctx, InviteInput{Username: "dave", LinuxUser: "alice", Role: RoleOperator}); err != nil {
		t.Errorf("re-inviting after expiry: %v", err)
	}
}

func TestLastAdmin(t *testing.T) {
	f := newFixture(t)
	f.setUp(t)
	adminID, err := f.svc.AccountID(f.ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	viewer := RoleViewer
	if err := f.svc.UpdateAccount(f.ctx, adminID, AccountChange{Role: &viewer}); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("demoting the only admin: %v", err)
	}
	yes := true
	if err := f.svc.UpdateAccount(f.ctx, adminID, AccountChange{Disabled: &yes}); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("disabling the only admin: %v", err)
	}
	if err := f.svc.DeleteAccount(f.ctx, adminID); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("deleting the only admin: %v", err)
	}

	// With a second admin, the first can go.
	f.invite(t, "root2", RoleAdmin, nil)
	if err := f.svc.UpdateAccount(f.ctx, adminID, AccountChange{Role: &viewer}); err != nil {
		t.Errorf("demoting one of two admins: %v", err)
	}
}

func TestDisableAndDelete(t *testing.T) {
	f := newFixture(t)
	f.setUp(t)
	secret, token := f.invite(t, "bob", RoleOperator, nil)
	id, _ := f.svc.AccountID(f.ctx, "bob")

	yes, no := true, false
	if err := f.svc.UpdateAccount(f.ctx, id, AccountChange{Disabled: &yes}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Authenticate(f.ctx, token); !errors.Is(err, ErrNoSession) {
		t.Error("a disabled account's session survived")
	}
	f.clock.advance(totpPeriod * time.Second)
	if _, err := f.svc.Login(f.ctx, Credentials{"bob", "another long password", f.code(t, secret)}, f.client); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("a disabled account signed in: %v", err)
	}
	if err := f.svc.UpdateAccount(f.ctx, id, AccountChange{Disabled: &no}); err != nil {
		t.Fatal(err)
	}
	f.clock.advance(totpPeriod * time.Second)
	if _, err := f.svc.Login(f.ctx, Credentials{"bob", "another long password", f.code(t, secret)}, f.client); err != nil {
		t.Errorf("re-enabled account: %v", err)
	}

	if err := f.svc.DeleteAccount(f.ctx, id); err != nil {
		t.Fatal(err)
	}
	if list, _ := f.svc.Accounts(f.ctx); len(list) != 1 || list[0].Username != "admin" {
		t.Errorf("Accounts() after delete = %+v", list)
	}
	if err := f.svc.DeleteAccount(f.ctx, id); !errors.Is(err, ErrNoAccount) {
		t.Errorf("deleting twice: %v", err)
	}
}
