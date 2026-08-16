package config

import (
	"fmt"
	"os"
	"strconv"
)

type Config struct {
	UpstreamKey   string
	UpstreamURL   string
	RedisAddr     string
	RedisPassword string
	SQLitePath    string
	APIPort       int
	AdminPort     int
	AdminBind     string
	JWTSecret     string
	LogLevel      string
	AdminUsername string
	AdminPassword string
}

func Load() (Config, error) {
	c := Config{
		UpstreamKey:   os.Getenv("UPSTREAM_KEY"),
		UpstreamURL:   getenv("UPSTREAM_URL", "https://webipapi.cliproxy.com/api/getIpInfo"),
		RedisAddr:     getenv("REDIS_ADDR", "127.0.0.1:6379"),
		RedisPassword: os.Getenv("REDIS_PASSWORD"),
		SQLitePath:    getenv("SQLITE_PATH", "./data.db"),
		APIPort:       getint("API_PORT", 8080),
		AdminPort:     getint("ADMIN_PORT", 8081),
		AdminBind:     getenv("ADMIN_BIND", "127.0.0.1"),
		JWTSecret:     os.Getenv("JWT_SECRET"),
		LogLevel:      getenv("LOG_LEVEL", "info"),
		AdminUsername: getenv("ADMIN_USERNAME", "admin"),
		AdminPassword: os.Getenv("ADMIN_PASSWORD"),
	}
	if c.AdminBind != "127.0.0.1" {
		return Config{}, fmt.Errorf("ADMIN_BIND must be 127.0.0.1")
	}
	if c.UpstreamKey == "" {
		return Config{}, fmt.Errorf("UPSTREAM_KEY is required")
	}
	if len(c.JWTSecret) < 32 {
		return Config{}, fmt.Errorf("JWT_SECRET must contain at least 32 characters")
	}
	return c, nil
}

func getenv(k, fallback string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fallback
}

func getint(k string, fallback int) int {
	v, err := strconv.Atoi(os.Getenv(k))
	if err != nil {
		return fallback
	}
	return v
}
