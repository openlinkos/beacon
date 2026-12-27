package sshgate

import (
	"strings"
	"testing"
	"time"
)

// TestSQLSecrets: a statement's record keeps none of the passwords it sets, however the statement writes
// them, and the rest of it as it was sent.
func TestSQLSecrets(t *testing.T) {
	t.Parallel()
	const pw = "hunter2-Pa55"
	for in, want := range map[string]string{
		// PostgreSQL's literals
		"ALTER ROLE app PASSWORD $$hunter2-Pa55$$":                                                          "ALTER ROLE app PASSWORD '***'",
		"ALTER ROLE app WITH ENCRYPTED PASSWORD $x$hunter2-Pa55$x$ LOGIN":                                   "ALTER ROLE app WITH ENCRYPTED PASSWORD '***' LOGIN",
		"ALTER ROLE app PASSWORD $$hunter2-Pa55":                                                            "ALTER ROLE app PASSWORD '***'",
		"ALTER ROLE app PASSWORD U&'hunter2-Pa55'":                                                          "ALTER ROLE app PASSWORD '***'",
		"ALTER ROLE app PASSWORD e'\\x68unter2-Pa55' VALID UNTIL '2027'":                                    "ALTER ROLE app PASSWORD '***' VALID UNTIL '2027'",
		"ALTER ROLE app PASSWORD /* new */ 'hunter2-Pa55'":                                                  "ALTER ROLE app PASSWORD /* new */ '***'",
		"ALTER ROLE app PASSWORD /* a /* b */ 'c' */ 'hunter2-Pa55'":                                        "ALTER ROLE app PASSWORD /* a /* b */ '***' */ '***'",
		"ALTER ROLE app PASSWORD -- new\n 'hunter2-Pa55'":                                                   "ALTER ROLE app PASSWORD -- new\n '***'",
		"ALTER ROLE app PASSWORD\u00a0'hunter2-Pa55'":                                                       "ALTER ROLE app PASSWORD\u00a0'***'",
		"ALTER ROLE app PASSWORD 'hunter2'\n  '-Pa55'":                                                      "ALTER ROLE app PASSWORD '***'\n  '***'",
		"DO $$BEGIN EXECUTE 'ALTER ROLE app PASSWORD ''hunter2-Pa55'''; END$$":                              "DO $$BEGIN EXECUTE 'ALTER ROLE app PASSWORD '***''; END$$",
		"DO 'BEGIN EXECUTE ''ALTER ROLE app PASSWORD ''''hunter2-Pa55'''' LOGIN''; END'":                    "DO 'BEGIN EXECUTE ''ALTER ROLE app PASSWORD '***' LOGIN''; END'",
		"ALTER ROLE app PASSWORD '' VALID UNTIL '2027-01-01'":                                               "ALTER ROLE app PASSWORD '***' VALID UNTIL '2027-01-01'",
		"ALTER ROLE app PASSWORD 'it''s hunter2-Pa55'":                                                      "ALTER ROLE app PASSWORD '***'",
		"CREATE USER MAPPING FOR app SERVER s OPTIONS (user 'u', password 'hunter2-Pa55')":                  "CREATE USER MAPPING FOR app SERVER s OPTIONS (user 'u', password '***')",
		"CREATE SUBSCRIPTION s CONNECTION 'host=db.example.com password=hunter2-Pa55 user=u' PUBLICATION p": "CREATE SUBSCRIPTION s CONNECTION 'host=db.example.com password='***' user=u' PUBLICATION p",
		"SELECT dblink('postgresql://app:hunter2-Pa55@db.example.com/shop', 'SELECT 1')":                    "SELECT dblink('postgresql://app:'***'@db.example.com/shop', 'SELECT 1')",
		"SELECT dblink($$host=h password=hunter2-Pa55$$)":                                                   "SELECT dblink($$host=h password='***'$$)",
		// MySQL's and MariaDB's
		"CREATE USER app IDENTIFIED VIA mysql_native_password USING PASSWORD('hunter2-Pa55')": "CREATE USER app IDENTIFIED VIA mysql_native_password USING PASSWORD('***')",
		"SELECT PASSWORD('hunter2-Pa55')": "SELECT PASSWORD('***')",
		"ALTER USER app IDENTIFIED BY 'new-hunter2-Pa55' REPLACE 'hunter2-Pa55' RETAIN CURRENT PASSWORD": "ALTER USER app IDENTIFIED BY '***' REPLACE '***' RETAIN CURRENT PASSWORD",
		"SET PASSWORD FOR 'app'@'%' = 'x-hunter2-Pa55' REPLACE 'hunter2-Pa55'":                           "SET PASSWORD FOR 'app'@'%' = '***' REPLACE '***'",
		"CREATE USER a IDENTIFIED BY 'hunter2-Pa55', b IDENTIFIED BY \"hunter2-Pa55\" COMMENT 'kept'":    "CREATE USER a IDENTIFIED BY '***', b IDENTIFIED BY '***' COMMENT 'kept'",
		"CREATE USER a IDENTIFIED BY 'hun\\'ter2-Pa55' COMMENT 'kept'":                                   "CREATE USER a IDENTIFIED BY '***' COMMENT 'kept'",
		"CREATE USER a IDENTIFIED WITH caching_sha2_password AS 0x68756E746572322D50613535":              "CREATE USER a IDENTIFIED WITH caching_sha2_password AS '***'",
		"/*!80000 ALTER USER a IDENTIFIED /*!80000 BY*/ 'hunter2-Pa55' */":                               "/*!80000 ALTER USER a IDENTIFIED /*!80000 BY*/ '***' */",
		"ALTER USER a IDENTIFIED BY /*!80000 'hunter2-Pa55' */":                                          "ALTER USER a IDENTIFIED BY /*!80000 '***' */",
		"SET PASSWORD = _utf8mb4 'hunter2-Pa55'":                                                         "SET PASSWORD = '***'",
		"PREPARE s FROM 'ALTER USER a IDENTIFIED BY \\'hunter2-Pa55\\''":                                 "PREPARE s FROM 'ALTER USER a IDENTIFIED BY '***''",
		"SET @s = CONCAT('ALTER USER a IDENTIFIED BY \"hunter2-Pa55\"')":                                 "SET @s = CONCAT('ALTER USER a IDENTIFIED BY '***'')",
		// SQL Server's
		"ALTER LOGIN [app] WITH PASSWORD = N'hunter2-Pa55' OLD_PASSWORD = N'x-hunter2-Pa55'":     "ALTER LOGIN [app] WITH PASSWORD = '***' OLD_PASSWORD = '***'",
		"CREATE LOGIN app WITH PASSWORD = 0x68756E746572322D50613535 HASHED, SID = 0x01":         "CREATE LOGIN app WITH PASSWORD = '***' HASHED, SID = 0x01",
		"EXEC sp_addlogin 'app',\n  N'hunter2-Pa55'\nSELECT 'kept'":                              "EXEC sp_addlogin '***',\n  N'***'\nSELECT 'kept'",
		"EXEC sp_setapprole 'r', {Encrypt N'hunter2-Pa55'}, 'odbc'":                              "EXEC sp_setapprole '***', {Encrypt N'***'}, '***'",
		"SELECT * FROM OPENROWSET('MSOLEDBSQL', 'Server=h;UID=u;PWD=hunter2-Pa55;', 'SELECT 1')": "SELECT * FROM OPENROWSET('MSOLEDBSQL', 'Server=h;UID=u;PWD='***';', 'SELECT 1')",
		"SELECT * FROM OPENROWSET('MSOLEDBSQL', 'Server=h;PWD={hunter2-Pa55 };', 'SELECT 1')":    "SELECT * FROM OPENROWSET('MSOLEDBSQL', 'Server=h;PWD='***';', 'SELECT 1')",
		"SET @sql = N'ALTER LOGIN a WITH PASSWORD = ' + QUOTENAME(N'hunter2-Pa55', '''')":        "SET @sql = N'ALTER LOGIN a WITH PASSWORD = '***', '***')",
		// columns and JSON
		"UPDATE users SET \"password\" = 'hunter2-Pa55' WHERE id = '7'":            "UPDATE users SET \"password\" = '***' WHERE id = '7'",
		"UPDATE users SET [password]= CONCAT('hunter2', '-Pa55') WHERE id = '7'":   "UPDATE users SET [password]= CONCAT('***', '***') WHERE id = '7'",
		"INSERT INTO t VALUES ('{\"password\": \"hunter2-Pa55\", \"id\": \"7\"}')": "INSERT INTO t VALUES ('{\"password\": '***', \"id\": \"7\"}')",
		// what is no secret
		"SELECT * FROM a JOIN b ON a.secret=b.secret WHERE a.password = $1 AND b.pwd = :pwd": "SELECT * FROM a JOIN b ON a.secret=b.secret WHERE a.password = $1 AND b.pwd = :pwd",
		"SELECT password, name FROM users WHERE name = 'app'":                                "SELECT password, name FROM users WHERE name = 'app'",
		"SELECT REPLACE('a', 'b', 'c')":                                                      "SELECT REPLACE('a', 'b', 'c')",
		"ALTER USER a IDENTIFIED BY 'hunter2-Pa55'; SELECT REPLACE('a', 'b', 'c')":           "ALTER USER a IDENTIFIED BY '***'; SELECT REPLACE('a', 'b', 'c')",
		"SELECT 'https://db.example.com:5432/x@y'":                                           "SELECT 'https://db.example.com:5432/x@y'",
		"ALTER USER a PASSWORD EXPIRE COMMENT 'kept'":                                        "ALTER USER a PASSWORD EXPIRE COMMENT 'kept'",
	} {
		got := sqlText(in)
		if got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
		if strings.Contains(got, pw) || strings.Contains(got, "hunter2") {
			t.Errorf("%s keeps the password", got)
		}
	}
}

// The work a statement takes grows with its size, not with its square, whatever it is made of.
func TestSQLSecretsLinear(t *testing.T) { // not beside others: it compares how long work takes
	for name, part := range map[string]string{
		"parentheses": "password((", "quotes": "password'\\'", "comments": "password/*", "nested": "password/*/*", "dollars": "password $a", "for": "password for a ",
		"brackets": "sp_addlogin {'", "quote runs": "password''''", "equals": "password=", "hashes": "password #", "urls": "a://b:", "pairs": "'password=x", "escapes": `\'`,
	} {
		t.Run(name, func(t *testing.T) {
			const size = 8 << 10
			small, large := strings.Repeat(part, size/len(part))+" 'password=x'", strings.Repeat(part, 8*size/len(part))+" 'password=x'"
			if short, long := growth(8, 24, func() { _ = sqlText(small) }, func() { _ = sqlText(large) }); long >= 24*short {
				t.Errorf("%v for %d bytes, %v for 8 times as many", short, size, long)
			}
		})
	}
}

// growth is how long two runs of the same work take, the long one on so many times as much, for a test that
// it does not grow with the square: a comparison that holds on a slow machine and under the race detector.
// The short one is run as many times in a row, and what one of them took is told: a busy machine holds up a
// long run more often than a short one, and two of about the same length alike. Each is the least of a few,
// and more are made while long takes most times as long as short or more.
func growth(times int, most time.Duration, short, long func()) (s, l time.Duration) {
	took := func(times int, f func()) time.Duration {
		start := time.Now()
		for range times {
			f()
		}
		return max(time.Since(start)/time.Duration(times), 100*time.Microsecond)
	}
	s, l = time.Hour, time.Hour
	for range 5 {
		for range 2 {
			s = min(s, took(times, short))
		}
		if l = min(l, took(1, long)); l < most*s {
			break
		}
	}
	return s, l
}

func FuzzSQLSecrets(f *testing.F) {
	for _, s := range []string{"ALTER ROLE a PASSWORD $x$p$x$", "SET PASSWORD FOR 'u'@'%' = 'x'", "sp_addlogin {a 'b'\n}, 0x", "password\\\"=\\'x", "IDENTIFIED BY _utf8'x' '' '''",
		"'password=x' a://b:c@d", "PASSWORD /*/* */ || + ('"} {
		f.Add(s, "near '"+s)
	}
	f.Fuzz(func(t *testing.T, s, msg string) {
		at := 0
		for _, p := range sqlSecrets(s) {
			if p.from < at || p.to < p.from || p.to > len(s) || p.in < p.from || p.inTo > p.to {
				t.Fatalf("%q: a span %+v after %d", s, p, at)
			}
			at = p.to
		}
		_ = sqlText(s)
		_ = quotesHidden(scrubSecrets(s, msg))
	})
}
