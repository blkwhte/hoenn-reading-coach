package main

import (
	"context"
	"net/http"
)

// requireAuth checks for a valid session before allowing access to a route
func requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		session, _ := store.Get(r, "hoenn-session")
		
		userID, ok := session.Values["user_id"].(uint)
		
		// If there is no user_id in the cookie, kick them back to login
		if !ok || userID == 0 {
			http.Redirect(w, r, "/login", http.StatusTemporaryRedirect)
			return
		}

		// (Optional) Fetch the full user from the DB and pass it along in the request context
		var user User
		DB.First(&user, userID)
		ctx := context.WithValue(r.Context(), "user", user)

		// Let them through to the protected page!
		next.ServeHTTP(w, r.WithContext(ctx))
	}
}