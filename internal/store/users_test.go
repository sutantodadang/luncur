package store

import (
	"errors"
	"strings"
	"testing"
)

func TestCreateAndAuthenticateUser(t *testing.T) {
	s := openTest(t)
	u, err := s.CreateUser("a@b.co", "s3cret-pw", "admin")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if u.Email != "a@b.co" || u.Role != "admin" || u.ID == 0 {
		t.Fatalf("bad user: %+v", u)
	}

	got, err := s.Authenticate("a@b.co", "s3cret-pw")
	if err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	if got.ID != u.ID {
		t.Fatalf("want id %d, got %d", u.ID, got.ID)
	}

	if _, err := s.Authenticate("a@b.co", "wrong"); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("want ErrAuthFailed, got %v", err)
	}
	if _, err := s.Authenticate("nobody@b.co", "s3cret-pw"); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("want ErrAuthFailed for unknown email, got %v", err)
	}
}

func TestCreateUserRejectsBadInput(t *testing.T) {
	s := openTest(t)
	if _, err := s.CreateUser("a@b.co", "longpw12", "superuser"); err == nil {
		t.Fatal("want error for invalid role")
	}
	if _, err := s.CreateUser("", "longpw12", "member"); err == nil {
		t.Fatal("want error for empty email")
	}
	if _, err := s.CreateUser("dup@b.co", "longpw12", "member"); err != nil {
		t.Fatalf("first create: %v", err)
	}
	if _, err := s.CreateUser("dup@b.co", "longpw12", "member"); err == nil {
		t.Fatal("want error for duplicate email")
	}
}

func TestCreateUserRejectsShortPassword(t *testing.T) {
	s := openTest(t)
	if _, err := s.CreateUser("short@b.co", "pw", "member"); err == nil {
		t.Fatal("want error for short password")
	}
}

func TestUpdatePassword(t *testing.T) {
	s := openTest(t)
	u, err := s.CreateUser("pw@b.co", "oldpassword", "member")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := s.UpdatePassword(u.ID, "newpassword"); err != nil {
		t.Fatalf("update: %v", err)
	}
	if _, err := s.Authenticate("pw@b.co", "newpassword"); err != nil {
		t.Fatalf("authenticate new: %v", err)
	}
	if _, err := s.Authenticate("pw@b.co", "oldpassword"); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("want ErrAuthFailed for old password, got %v", err)
	}

	var ve *ValidationError
	if err := s.UpdatePassword(u.ID, "short"); !errors.As(err, &ve) {
		t.Fatalf("want ValidationError for short password, got %v", err)
	}
	if err := s.UpdatePassword(9999, "newpassword"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound for unknown id, got %v", err)
	}
}

func TestUpdateEmail(t *testing.T) {
	s := openTest(t)
	u1, err := s.CreateUser("one@b.co", "password123", "member")
	if err != nil {
		t.Fatalf("create 1: %v", err)
	}
	u2, err := s.CreateUser("two@b.co", "password123", "member")
	if err != nil {
		t.Fatalf("create 2: %v", err)
	}

	if err := s.UpdateEmail(u1.ID, " MiXeD@Case.Co "); err != nil {
		t.Fatalf("update email: %v", err)
	}
	if _, err := s.Authenticate("mixed@case.co", "password123"); err != nil {
		t.Fatalf("authenticate normalized email: %v", err)
	}

	if err := s.UpdateEmail(u1.ID, "two@b.co"); err == nil || !strings.Contains(err.Error(), "UNIQUE") {
		t.Fatalf("want UNIQUE constraint error for taken email, got %v", err)
	}

	var ve *ValidationError
	if err := s.UpdateEmail(u2.ID, ""); !errors.As(err, &ve) {
		t.Fatalf("want ValidationError for empty email, got %v", err)
	}
	if err := s.UpdateEmail(9999, "nobody@b.co"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound for unknown id, got %v", err)
	}
}

func TestListAndDeleteUsers(t *testing.T) {
	s := openTest(t)
	a, _ := s.CreateUser("a@example.com", "password123", "admin")
	b, _ := s.CreateUser("b@example.com", "password123", "member")
	if _, err := s.db.Exec(`INSERT INTO api_tokens (user_id, hash, name) VALUES (?, 'hash-t1', 't1')`, b.ID); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListUsers()
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %+v err=%v", list, err)
	}
	if list[0].ID != a.ID || list[1].TokenCount != 1 || list[0].TokenCount != 0 {
		t.Fatalf("rows: %+v", list)
	}
	if err := s.DeleteUser(b.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUser(b.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
	// Cascade: b's token is gone.
	var remaining int
	if err := s.db.QueryRow(`SELECT count(*) FROM api_tokens WHERE user_id = ?`, b.ID).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("tokens survived user delete: count=%d err=%v", remaining, err)
	}
}
