package db_test

import (
	"database/sql"
	"fmt"

	"github.com/codedbyshoe/go-web"
	"github.com/codedbyshoe/go-web/db"
)

func ExampleMapNotFound() {
	err := db.MapNotFound(sql.ErrNoRows, "user not found")
	fmt.Println(web.ErrorStatus(err), err)
	// Output:
	// 404 user not found
}
