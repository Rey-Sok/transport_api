package config

import (
	"errors"
	"log"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

var DB *gorm.DB

func ConnectDatabase() {
	if err := loadEnvFile(".env"); err != nil {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			log.Fatalf("Cannot load .env: %v", pathErr)
		}

		// Avoid exposing environment values or secrets.
		log.Fatal("Cannot load .env: invalid file syntax")
	}

	simpleProtocol, err := databaseSimpleProtocol()
	if err != nil {
		log.Fatal("Database configuration: ", err)
	}
	db, err := gorm.Open(
		postgres.New(postgres.Config{DSN: databaseURL(), PreferSimpleProtocol: simpleProtocol}),
		&gorm.Config{},
	)
	if err != nil {
		log.Fatal("Database connection failed: ", err)
	}

	// Get underlying SQL database connection.
	sqlDB, err := db.DB()
	if err != nil {
		log.Fatal("Failed to get database connection: ", err)
	}

	// Connection pool settings.
	sqlDB.SetMaxOpenConns(25)
	sqlDB.SetMaxIdleConns(10)
	sqlDB.SetConnMaxLifetime(time.Hour)
	sqlDB.SetConnMaxIdleTime(10 * time.Minute)

	// Verify database connection.
	if err := sqlDB.Ping(); err != nil {
		log.Fatal("Database ping failed: ", err)
	}

	DB = db

	log.Println("PostgreSQL connected successfully")
}

func loadEnvFile(path string) error {
	err := godotenv.Load(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Transaction poolers may not preserve named prepared statements across requests.
func databaseSimpleProtocol() (bool, error) {
	value := os.Getenv("DB_PREFER_SIMPLE_PROTOCOL")
	if value == "" {
		return false, nil
	}
	enabled, err := strconv.ParseBool(value)
	if err != nil {
		return false, errors.New("DB_PREFER_SIMPLE_PROTOCOL must be true or false")
	}
	return enabled, nil
}

func databaseURL() string {
	if dsn := strings.TrimSpace(os.Getenv("DATABASE_URL")); dsn != "" {
		return dsn
	}

	port := os.Getenv("DB_PORT")
	if port == "" {
		port = "5432"
	}

	dsn := url.URL{
		Scheme: "postgres",
		User: url.UserPassword(
			os.Getenv("DB_USERNAME"),
			os.Getenv("DB_PASSWORD"),
		),
		Host: net.JoinHostPort(
			os.Getenv("DB_HOST"),
			port,
		),
		Path: "/" + os.Getenv("DB_NAME"),
	}

	if sslMode := os.Getenv("DB_SSL_MODE"); sslMode != "" {
		dsn.RawQuery = url.Values{
			"sslmode": {sslMode},
		}.Encode()
	}

	return dsn.String()
}
