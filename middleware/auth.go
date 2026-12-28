package middleware

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type contextKey string

const (
	UserIDKey contextKey = "user_id"
	EmailKey  contextKey = "email"
	NameKey   contextKey = "name"
)

type AuthMiddleware struct {
	jwtSecret    string
	supabaseURL  string
	publicKeyMu  sync.RWMutex
	publicKeys   map[string]*ecdsa.PublicKey
	lastFetch    time.Time
	fetchTimeout time.Duration
	// fetchMu is held while asking for keys. It also guards lastTry.
	fetchMu sync.Mutex
	lastTry time.Time
}

func NewAuthMiddleware(jwtSecret, supabaseURL string) *AuthMiddleware {
	return &AuthMiddleware{
		jwtSecret:    jwtSecret,
		supabaseURL:  supabaseURL,
		fetchTimeout: 1 * time.Hour,
	}
}

func (m *AuthMiddleware) Authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader := r.Header.Get("Authorization")
		if authHeader == "" {
			respondError(w, http.StatusUnauthorized, "missing authorization header")
			return
		}

		parts := strings.Split(authHeader, " ")
		if len(parts) != 2 || parts[0] != "Bearer" {
			respondError(w, http.StatusUnauthorized, "invalid authorization header format")
			return
		}

		tokenString := parts[1]
		if len(tokenString) == 0 {
			respondError(w, http.StatusUnauthorized, "empty token")
			return
		}

		token, err := jwt.Parse(tokenString, func(token *jwt.Token) (interface{}, error) {
			if m.jwtSecret == "" {
				log.Printf("[AUTH] JWT secret not configured")
				return nil, fmt.Errorf("jwt secret not configured")
			}

			if strings.HasPrefix(m.jwtSecret, "eyJ") {
				log.Printf("[AUTH] JWT secret appears to be a token, not a secret")
				return nil, fmt.Errorf("SUPABASE_JWT_SECRET is set to a JWT token instead of the JWT secret string")
			}

			alg := token.Method.Alg()

			switch alg {
			case "HS256":
				if decodedSecret, err := base64.StdEncoding.DecodeString(m.jwtSecret); err == nil {
					return decodedSecret, nil
				}
				return []byte(m.jwtSecret), nil
			case "ES256":
				kid, _ := token.Header["kid"].(string)
				publicKey, err := m.getSupabasePublicKey(kid)
				if err != nil {
					log.Printf("[AUTH] Failed to get Supabase public key: %v", err)
					return nil, fmt.Errorf("ES256 verification failed: %w. Please ensure frontend sends access_token, not id_token", err)
				}
				return publicKey, nil
			default:
				log.Printf("[AUTH] Unexpected signing method: %v", alg)
				return nil, fmt.Errorf("unexpected signing method: %v", alg)
			}
		}, jwt.WithExpirationRequired(), jwt.WithAudience("authenticated"))

		if err != nil {
			log.Printf("[AUTH] Token refused: %v", err)
			respondError(w, http.StatusUnauthorized, "invalid token")
			return
		}

		if !token.Valid {
			respondError(w, http.StatusUnauthorized, "invalid token")
			return
		}

		claims, ok := token.Claims.(jwt.MapClaims)
		if !ok {
			respondError(w, http.StatusUnauthorized, "invalid token claims")
			return
		}
		userID, ok := claims["sub"].(string)
		if !ok {
			respondError(w, http.StatusUnauthorized, "user id not found in token")
			return
		}

		email, _ := claims["email"].(string)
		name := ""
		if metadata, ok := claims["user_metadata"].(map[string]interface{}); ok {
			// Google sends full_name, the sign up form stores name.
			for _, key := range []string{"full_name", "name"} {
				if n, _ := metadata[key].(string); name == "" {
					name = n
				}
			}
		}

		ctx := context.WithValue(r.Context(), UserIDKey, userID)
		if email != "" {
			ctx = context.WithValue(ctx, EmailKey, email)
		}
		if name != "" {
			ctx = context.WithValue(ctx, NameKey, name)
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func GetUserID(ctx context.Context) (string, bool) {
	userID, ok := ctx.Value(UserIDKey).(string)
	return userID, ok
}

func GetUserEmail(ctx context.Context) (string, bool) {
	email, ok := ctx.Value(EmailKey).(string)
	return email, ok
}

func GetUserName(ctx context.Context) (string, bool) {
	name, ok := ctx.Value(NameKey).(string)
	return name, ok
}

// getSupabasePublicKey asks for new keys at most once a minute. Anyone can send a token that names an
// unknown key, and must not make others wait for that.
func (m *AuthMiddleware) getSupabasePublicKey(kid string) (*ecdsa.PublicKey, error) {
	key, isFresh := m.knownKey(kid)
	if key != nil && isFresh {
		return key, nil
	}
	if key != nil {
		// Old, but good until somebody has the new ones.
		if !m.fetchMu.TryLock() {
			return key, nil
		}
	} else {
		m.fetchMu.Lock()
	}
	defer m.fetchMu.Unlock()

	// Somebody else can have got them in the meantime.
	if key, isFresh = m.knownKey(kid); key != nil && isFresh {
		return key, nil
	}
	pause := time.Minute
	if m.lastFetch.IsZero() {
		// Nobody can sign in before the first keys are here.
		pause = 2 * time.Second
	}
	if time.Since(m.lastTry) >= pause {
		err := m.fetchKeys()
		m.lastTry = time.Now()
		if err != nil && key == nil {
			return nil, err
		}
		if fetched, _ := m.knownKey(kid); fetched != nil || err == nil {
			key = fetched
		}
	}
	if key == nil {
		return nil, fmt.Errorf("unknown key")
	}
	return key, nil
}

func (m *AuthMiddleware) knownKey(kid string) (*ecdsa.PublicKey, bool) {
	m.publicKeyMu.RLock()
	defer m.publicKeyMu.RUnlock()
	return m.publicKeys[kid], time.Since(m.lastFetch) < m.fetchTimeout
}

func (m *AuthMiddleware) fetchKeys() error {
	if m.supabaseURL == "" {
		return fmt.Errorf("SUPABASE_URL not configured")
	}

	baseURL := strings.TrimSuffix(m.supabaseURL, "/")
	jwksURLs := []string{
		baseURL + "/auth/v1/.well-known/jwks.json",
		baseURL + "/.well-known/jwks.json",
		baseURL + "/auth/.well-known/jwks.json",
	}

	var resp *http.Response
	for _, url := range jwksURLs {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
		client := &http.Client{Timeout: 5 * time.Second}
		tryResp, err := client.Do(req)
		cancel()

		if err == nil && tryResp.StatusCode == http.StatusOK {
			resp = tryResp
			break
		}
		if tryResp != nil {
			tryResp.Body.Close()
		}
	}

	if resp == nil {
		return fmt.Errorf("failed to fetch JWKS from Supabase")
	}
	defer resp.Body.Close()

	var jwks struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			X   string `json:"x"`
			Y   string `json:"y"`
			Crv string `json:"crv"`
		} `json:"keys"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&jwks); err != nil {
		return fmt.Errorf("failed to decode JWKS: %w", err)
	}

	newPublicKeys := make(map[string]*ecdsa.PublicKey)
	for _, key := range jwks.Keys {
		xBytes, err := base64.RawURLEncoding.DecodeString(key.X)
		if err != nil {
			continue
		}
		yBytes, err := base64.RawURLEncoding.DecodeString(key.Y)
		if err != nil {
			continue
		}

		pubKey := &ecdsa.PublicKey{
			Curve: getCurve(key.Crv),
			X:     new(big.Int).SetBytes(xBytes),
			Y:     new(big.Int).SetBytes(yBytes),
		}
		newPublicKeys[key.Kid] = pubKey
	}

	m.publicKeyMu.Lock()
	defer m.publicKeyMu.Unlock()
	m.publicKeys = newPublicKeys
	m.lastFetch = time.Now()
	return nil
}

func getCurve(crv string) *elliptic.CurveParams {
	switch crv {
	case "P-256":
		return elliptic.P256().Params()
	case "P-384":
		return elliptic.P384().Params()
	case "P-521":
		return elliptic.P521().Params()
	default:
		return elliptic.P256().Params()
	}
}

func respondError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": message})
}
