package utils

import (
	"fmt"
	"realtime-chat/models"

	"github.com/golang-jwt/jwt/v5"
)

func ValidateJWT(tokenString string, secret string) (*models.Claims, error) {
	claims := &models.Claims{}
	token, err := jwt.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (interface{}, error) {
		return []byte(secret), nil
	})

	if err != nil || !token.Valid {
		return nil, fmt.Errorf("invalid token")
	}

	return claims, nil
}
