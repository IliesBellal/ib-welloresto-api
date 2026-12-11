package orderfees

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

const checkQuery = `SELECT to_regclass\('order_fees'\) IS NOT NULL`

func newMock(t *testing.T) (sqlmock.Sqlmock, QueryRower) {
	t.Helper()
	resetForTest()
	t.Cleanup(resetForTest)
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return mock, db
}

func TestAvailable_PresentCheckedOnce(t *testing.T) {
	t.Setenv("DB_DIALECT", "postgres")
	mock, db := newMock(t)
	mock.ExpectQuery(checkQuery).WillReturnRows(sqlmock.NewRows([]string{"ok"}).AddRow(true))

	for i := 0; i < 3; i++ {
		if !Available(context.Background(), db) {
			t.Fatalf("call %d: want available", i)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestAvailable_AbsentNotRecheckedWithinAMinute(t *testing.T) {
	t.Setenv("DB_DIALECT", "postgres")
	mock, db := newMock(t)
	mock.ExpectQuery(checkQuery).WillReturnRows(sqlmock.NewRows([]string{"ok"}).AddRow(false))

	if Available(context.Background(), db) {
		t.Fatal("want absent")
	}
	// Deuxième appel : pas de nouvelle requête (sqlmock échouerait).
	if Available(context.Background(), db) {
		t.Fatal("want absent")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestAvailable_CheckErrorFallsBack(t *testing.T) {
	t.Setenv("DB_DIALECT", "postgres")
	mock, db := newMock(t)
	mock.ExpectQuery(checkQuery).WillReturnError(errors.New("boom"))
	mock.ExpectQuery(checkQuery).WillReturnRows(sqlmock.NewRows([]string{"ok"}).AddRow(true))

	if Available(context.Background(), db) {
		t.Fatal("want fallback on error")
	}
	// Une erreur n'est pas retenue : l'appel suivant vérifie à nouveau.
	if !Available(context.Background(), db) {
		t.Fatal("want available after a successful check")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestAvailable_NotPostgres(t *testing.T) {
	t.Setenv("DB_DIALECT", "mysql")
	mock, db := newMock(t)
	if Available(context.Background(), db) {
		t.Fatal("want false outside Postgres")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSetForTest(t *testing.T) {
	_, db := newMock(t)
	restore := SetForTest(true)
	if !Available(context.Background(), db) {
		t.Fatal("want forced true")
	}
	restore()
	if Available(context.Background(), db) {
		t.Fatal("want default (MySQL dialect) after restore")
	}
}
