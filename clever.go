package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gorilla/sessions"
)

const (
	cleverAuthorizeEndpoint = "https://clever.com/oauth/authorize"
	cleverTokenURL          = "https://clever.com/oauth/tokens"
	cleverAPIBaseURL        = "https://api.clever.com/v3.0"
)

type cleverTokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
}

type cleverAPIClient struct {
	httpClient *http.Client
}

func newCleverAPIClient() *cleverAPIClient {
	return &cleverAPIClient{
		httpClient: &http.Client{Timeout: 20 * time.Second},
	}
}

func generateStateToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func cleverRoleToLocalRole(role string) string {
	switch role {
	case "teacher":
		return "teacher"
	case "student":
		return "student"
	case "district_admin":
		return "district_admin"
	case "staff", "school_admin":
		return "school_admin"
	default:
		return ""
	}
}

func buildCleverAuthorizeURL(state string) string {
	values := url.Values{}
	values.Set("response_type", "code")
	values.Set("client_id", os.Getenv("CLEVER_CLIENT_ID"))
	values.Set("redirect_uri", cleverRedirectURI())
	values.Set("state", state)
	return cleverAuthorizeEndpoint + "?" + values.Encode()
}

func cleverRedirectURI() string {
	if redirect := os.Getenv("CLEVER_REDIRECT_URI"); redirect != "" {
		return redirect
	}
	return "http://localhost:8080/auth/clever/callback"
}

func handleCleverLogin(w http.ResponseWriter, r *http.Request) {
	if os.Getenv("CLEVER_CLIENT_ID") == "" || os.Getenv("CLEVER_CLIENT_SECRET") == "" {
		http.Error(w, "Clever credentials are not configured", http.StatusInternalServerError)
		return
	}

	state, err := generateStateToken()
	if err != nil {
		http.Error(w, "Failed to start Clever auth", http.StatusInternalServerError)
		return
	}

	session, _ := store.Get(r, "hoenn-session")
	session.Values["clever_oauth_state"] = state
	if err := session.Save(r, w); err != nil {
		http.Error(w, "Failed to start Clever auth", http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, buildCleverAuthorizeURL(state), http.StatusFound)
}

func handleCleverCallback(w http.ResponseWriter, r *http.Request) {
	session, _ := store.Get(r, "hoenn-session")
	expectedState, _ := session.Values["clever_oauth_state"].(string)
	if expectedState == "" || r.URL.Query().Get("state") != expectedState {
		http.Error(w, "Invalid OAuth state", http.StatusBadRequest)
		return
	}

	code := r.URL.Query().Get("code")
	if code == "" {
		http.Error(w, "Missing OAuth code", http.StatusBadRequest)
		return
	}

	token, err := exchangeCleverCodeForToken(code)
	if err != nil {
		http.Error(w, "Failed to exchange Clever code", http.StatusBadGateway)
		return
	}

	client := newCleverAPIClient()
	me, err := client.getMe(token.AccessToken)
	if err != nil {
		http.Error(w, "Failed to fetch Clever profile", http.StatusBadGateway)
		return
	}

	cleverUserID := asString(me, "id")
	districtID := asString(me, "district")
	if cleverUserID == "" {
		http.Error(w, "Clever user ID missing in /me response", http.StatusBadGateway)
		return
	}

	userProfile, err := client.getUserByID(token.AccessToken, cleverUserID)
	if err != nil {
		http.Error(w, "Failed to fetch Clever user details", http.StatusBadGateway)
		return
	}

	roleHint := deriveLocalRoleFromClever(me, "")
	localUser, err := upsertUserFromClever(userProfile, &districtID, roleHint)
	if err != nil {
		http.Error(w, "Failed to save Clever user", http.StatusInternalServerError)
		return
	}

	districtTokenForSync := ""
	// Store district token from env if available for hybrid access.
	if districtID != "" {
		districtToken, tokenErr := fetchDistrictAppTokenForDistrict(districtID)
		if tokenErr != nil {
			log.Printf("warning: failed to fetch district token for district %s: %v", districtID, tokenErr)
		} else if districtToken != "" {
			saveDistrictToken(districtID, districtToken)
			districtTokenForSync = districtToken
		} else if envToken := os.Getenv("CLEVER_DISTRICT_TOKEN"); envToken != "" {
			// Local/dev fallback when district token lookup is unavailable.
			saveDistrictToken(districtID, envToken)
			districtTokenForSync = envToken
		}
	}

	// Security hardening: terminate any existing local session and cookie state.
	if err := destroySession(r, w, session); err != nil {
		log.Printf("warning: failed to destroy existing session before login: %v", err)
	}

	cleanSession, _ := store.New(r, "hoenn-session")
	cleanSession.Values["user_id"] = localUser.ID
	cleanSession.Values["role"] = localUser.Role
	if err := cleanSession.Save(r, w); err != nil {
		http.Error(w, "Failed to save session", http.StatusInternalServerError)
		return
	}

	// Best UX: keep login fast, then sync this user's sections in background.
	go syncUserOnLogin(localUser, cleverUserID, districtID, token.AccessToken, districtTokenForSync)

	http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
}

func exchangeCleverCodeForToken(code string) (*cleverTokenResponse, error) {
	clientID := os.Getenv("CLEVER_CLIENT_ID")
	clientSecret := os.Getenv("CLEVER_CLIENT_SECRET")
	redirectURI := cleverRedirectURI()
	if clientID == "" || clientSecret == "" {
		return nil, errors.New("missing clever oauth credentials")
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)

	req, err := http.NewRequest(http.MethodPost, cleverTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(clientID, clientSecret)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= http.StatusBadRequest {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("clever token exchange failed: %s", string(body))
	}

	var token cleverTokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&token); err != nil {
		return nil, err
	}
	return &token, nil
}

func fetchDistrictAppTokenForDistrict(districtID string) (string, error) {
	clientID := os.Getenv("CLEVER_CLIENT_ID")
	clientSecret := os.Getenv("CLEVER_CLIENT_SECRET")
	if clientID == "" || clientSecret == "" {
		return "", errors.New("missing clever oauth credentials")
	}
	if districtID == "" {
		return "", nil
	}

	tokenURL := cleverTokenURL + "?district_id=" + url.QueryEscape(districtID)
	req, err := http.NewRequest(http.MethodGet, tokenURL, nil)
	if err != nil {
		return "", err
	}
	req.SetBasicAuth(clientID, clientSecret)
	req.Header.Set("Accept", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= http.StatusBadRequest {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("district token lookup failed: %s", string(body))
	}

	var payload map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", err
	}

	// Common direct response shape.
	if token := asString(payload, "access_token"); token != "" {
		return token, nil
	}

	// Common list response shape.
	rawItems, ok := payload["data"].([]any)
	if !ok {
		return "", nil
	}
	for _, rawItem := range rawItems {
		item, ok := rawItem.(map[string]any)
		if !ok {
			continue
		}
		if nested := asMap(item, "data"); nested != nil {
			item = nested
		}
		token := asString(item, "access_token")
		if token == "" {
			continue
		}
		itemDistrictID := asString(item, "district")
		if itemDistrictID == "" {
			itemDistrictID = asString(item, "district_id")
		}
		if itemDistrictID == "" || itemDistrictID == districtID {
			return token, nil
		}
	}

	return "", nil
}

func handleCleverSync(w http.ResponseWriter, r *http.Request) {
	user, ok := r.Context().Value("user").(User)
	if !ok || user.Role != "district_admin" {
		http.Error(w, "Only district admins can trigger a full Clever roster sync", http.StatusUnauthorized)
		return
	}

	districtID := stringPtrValue(user.CleverDistrictID)
	token := chooseDistrictToken(districtID)
	if token == "" {
		http.Error(w, "No district token found. Set CLEVER_DISTRICT_TOKEN or store one for this district.", http.StatusBadRequest)
		return
	}

	client := newCleverAPIClient()
	if err := syncRosterFromClever(client, token, districtID); err != nil {
		http.Error(w, "Clever sync failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	markUserLastSyncAt(user.ID)

	http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
}

func syncUserOnLogin(localUser User, cleverUserID, districtID, ssoAccessToken, districtToken string) {
	client := newCleverAPIClient()

	var syncedSections []map[string]any
	var syncErr error

	syncedSections, syncErr = client.getSectionsForUser(ssoAccessToken, cleverUserID)
	if syncErr != nil {
		log.Printf("warning: user-scoped section fetch failed for user %d: %v", localUser.ID, syncErr)

		// Fallback to district token only if available.
		if districtToken == "" {
			districtToken = chooseDistrictToken(districtID)
		}
		if districtToken == "" {
			return
		}
		syncedSections, syncErr = client.getSectionsForUser(districtToken, cleverUserID)
		if syncErr != nil {
			log.Printf("warning: district-token fallback section fetch failed for user %d: %v", localUser.ID, syncErr)
			return
		}
	}

	// Upsert each section the user is currently enrolled in.
	seenSectionIDs := make(map[string]bool, len(syncedSections))
	for _, section := range syncedSections {
		sid := asString(section, "id")
		seenSectionIDs[sid] = true
		token := ssoAccessToken
		if syncErr != nil {
			token = districtToken
		}
		if err := upsertSectionFromClever(client, token, districtID, section); err != nil {
			log.Printf("warning: failed to upsert section %s for user %d: %v", sid, localUser.ID, err)
		}
	}

	// Remove the user from any local class that Clever no longer lists them in.
	archiveStaleUserSections(localUser, seenSectionIDs)

	markUserLastSyncAt(localUser.ID)
	exportDiagnosticJSON()
}

// archiveStaleUserSections removes a user from any locally-stored class whose
// Clever section ID was not present in the latest sync for that user. This is
// the per-login equivalent of the full archival sweep in syncRosterFromClever.
func archiveStaleUserSections(user User, seenSectionIDs map[string]bool) {
	if user.Role == "student" {
		// Load the classes this student is currently associated with.
		var enrolledClasses []Class
		if err := DB.Model(&user).Association("Classes").Find(&enrolledClasses); err != nil {
			log.Printf("warning: could not load classes for student %d during stale-section check: %v", user.ID, err)
			return
		}
		for _, c := range enrolledClasses {
			if c.CleverSectionID != nil && !seenSectionIDs[*c.CleverSectionID] {
				log.Printf("removing student %d from stale section %s (class %d)", user.ID, *c.CleverSectionID, c.ID)
				_ = DB.Model(&c).Association("Students").Delete(&user)
			}
		}
	} else if user.Role == "teacher" {
		// For teachers, flag sections they no longer teach rather than deleting,
		// so student data isn't orphaned. A full district sync will reconcile.
		var taughtClasses []Class
		if err := DB.Where("teacher_id = ? AND clever_section_id IS NOT NULL", user.ID).Find(&taughtClasses).Error; err != nil {
			log.Printf("warning: could not load classes for teacher %d during stale-section check: %v", user.ID, err)
			return
		}
		for _, c := range taughtClasses {
			if !seenSectionIDs[*c.CleverSectionID] {
				log.Printf("teacher %d no longer listed in section %s (class %d) — will reconcile on full sync", user.ID, *c.CleverSectionID, c.ID)
			}
		}
	}
}

func destroySession(r *http.Request, w http.ResponseWriter, session *sessions.Session) error {
	if session == nil {
		return nil
	}
	session.Values = map[interface{}]interface{}{}
	session.Options.MaxAge = -1
	return session.Save(r, w)
}

func markUserLastSyncAt(userID uint) {
	if userID == 0 {
		return
	}
	now := time.Now()
	DB.Model(&User{}).Where("id = ?", userID).Update("clever_last_sync_at", &now)
}

func chooseDistrictToken(districtID string) string {
	if envToken := os.Getenv("CLEVER_DISTRICT_TOKEN"); envToken != "" {
		if districtID != "" {
			saveDistrictToken(districtID, envToken)
		}
		return envToken
	}

	var saved CleverDistrictToken
	query := DB
	if districtID != "" {
		query = query.Where("district_id = ?", districtID)
	}
	result := query.Order("updated_at desc").Limit(1).Find(&saved)
	if result.Error == nil && result.RowsAffected > 0 {
		return saved.AccessToken
	}
	return ""
}

func saveDistrictToken(districtID, accessToken string) {
	if districtID == "" || accessToken == "" {
		return
	}
	var existing CleverDistrictToken
	result := DB.Where("district_id = ?", districtID).Limit(1).Find(&existing)
	if result.Error == nil && result.RowsAffected > 0 {
		existing.AccessToken = accessToken
		DB.Save(&existing)
		return
	}
	DB.Create(&CleverDistrictToken{DistrictID: districtID, AccessToken: accessToken})
}

func (c *cleverAPIClient) getUsers(accessToken string) ([]map[string]any, error) {
	return c.getPaginatedList(accessToken, cleverAPIBaseURL+"/users?limit=100")
}

func syncRosterFromClever(client *cleverAPIClient, districtToken, districtID string) error {
	// --- CREATE OUR TRACKER ---
	seenCleverIDs := make(map[string]bool)

	// --- PHASE 1: GLOBAL USER INGESTION ---
	allUsers, err := client.getUsers(districtToken)
	if err != nil {
		return err
	}

	for _, cleverUser := range allUsers {
		if role := deriveLocalRoleFromClever(cleverUser, ""); role == "" {
			continue
		}

		// Mark this user as "seen"
		cleverID := asString(cleverUser, "id")
		seenCleverIDs[cleverID] = true

		// Make sure they are active if they reappeared!
		cleverUser["status"] = "active"

		_, err := upsertUserFromClever(cleverUser, stringPtr(districtID), "")
		if err != nil {
			log.Printf("Warning: Failed to save user during global sync: %v", err)
			continue
		}
	}

	// --- PHASE 2: SECTION INGESTION ---
	sections, err := client.getSections(districtToken)
	if err != nil {
		return err
	}

	for _, section := range sections {
		if err := upsertSectionFromClever(client, districtToken, districtID, section); err != nil {
			log.Printf("warning: failed to upsert section %s: %v", asString(section, "id"), err)
		}
	}

	// --- PHASE 3: THE ARCHIVAL SWEEP ---
	var allDBUsers []User
	DB.Find(&allDBUsers)

	for _, dbUser := range allDBUsers {
		// If they have a Clever ID, but we didn't see them in this sync...
		if dbUser.CleverUserID != nil && !seenCleverIDs[*dbUser.CleverUserID] {
			if dbUser.Status != "archived" {
				dbUser.Status = "archived"
				DB.Save(&dbUser)

				sis := "Unknown"
				if dbUser.SisID != nil {
					sis = *dbUser.SisID
				}

				// TRIGGER THE ALARM SO WE CAN SEE WHO IT IS!
				log.Printf("\n🚨 ARCHIVED USER DETECTED 🚨\nRole: %s\nName: %s %s\nEmail: %s\nSIS ID: %s\n==============================\n",
					dbUser.Role, dbUser.FirstName, dbUser.LastName, dbUser.Email, sis)
			}
		}
	}

	exportDiagnosticJSON()

	return nil

}

func syncUserSectionsFromClever(client *cleverAPIClient, accessToken, cleverUserID, districtID string) error {
	if accessToken == "" || cleverUserID == "" {
		return errors.New("missing access token or clever user id for user sync")
	}
	sections, err := client.getSectionsForUser(accessToken, cleverUserID)
	if err != nil {
		return err
	}

	for _, section := range sections {
		if err := upsertSectionFromClever(client, accessToken, districtID, section); err != nil {
			return err
		}
	}
	return nil
}

func upsertSectionFromClever(client *cleverAPIClient, accessToken, districtID string, section map[string]any) error {
	sectionID := asString(section, "id")
	if sectionID == "" {
		return nil
	}

	className := asString(section, "name")
	if className == "" {
		className = "Section " + sectionID
	}

	school, _ := client.getSchoolForSection(accessToken, sectionID)
	schoolID := asString(school, "id")
	schoolName := asString(school, "name")

	var schoolModel School
	if schoolID != "" {
		cid := schoolID
		schoolLookup := DB.Where("clever_id = ?", schoolID).Limit(1).Find(&schoolModel)
		if schoolLookup.Error != nil {
			return schoolLookup.Error
		}
		if schoolLookup.RowsAffected == 0 {
			schoolModel = School{Name: schoolName, CleverID: &cid}
			DB.Create(&schoolModel)
		} else if schoolName != "" && schoolModel.Name != schoolName {
			schoolModel.Name = schoolName
			DB.Save(&schoolModel)
		}
	}

	sectionUsers, err := client.getUsersForSection(accessToken, sectionID, "")
	if err != nil {
		return err
	}

	var teacher User
	for _, sectionUser := range sectionUsers {
		role := deriveLocalRoleFromClever(sectionUser, "")
		if role == "teacher" || role == "school_admin" {
			teacher, err = upsertUserFromClever(sectionUser, stringPtr(districtID), "teacher")
			if err != nil {
				return err
			}
			teacher.Role = mergeRole(teacher.Role, "teacher")
			DB.Save(&teacher)
			break
		}
	}

	cid := sectionID
	var classModel Class
	classLookup := DB.Where("clever_section_id = ?", sectionID).Limit(1).Find(&classModel)
	if classLookup.Error != nil {
		return classLookup.Error
	}
	if classLookup.RowsAffected == 0 {
		classModel = Class{
			Name:            className,
			TeacherID:       teacher.ID,
			CleverSectionID: &cid,
		}
		if schoolID != "" {
			classModel.CleverSchoolID = &schoolID
		}
		DB.Create(&classModel)
	} else {
		classModel.Name = className
		if teacher.ID != 0 {
			classModel.TeacherID = teacher.ID
		}
		if schoolID != "" {
			classModel.CleverSchoolID = &schoolID
		}
		DB.Save(&classModel)
	}

	_ = DB.Model(&classModel).Association("Students").Clear()
	for _, sectionUser := range sectionUsers {
		role := deriveLocalRoleFromClever(sectionUser, "")
		if role != "student" {
			continue
		}
		student, err := upsertUserFromClever(sectionUser, stringPtr(districtID), "student")
		if err != nil {
			return err
		}
		student.Role = "student"
		DB.Save(&student)
		_ = DB.Model(&classModel).Association("Students").Append(&student)
	}

	return nil
}

func upsertUserFromClever(cleverUser map[string]any, districtID *string, roleHint string) (User, error) {
	cleverID := asString(cleverUser, "id")
	if cleverID == "" {
		return User{}, errors.New("clever user missing id")
	}

	email := asString(cleverUser, "email")
	if !isValidEmail(email) {
		if email != "" {
			log.Printf("warning: clever user %s has malformed email %q, substituting synthetic address", cleverID, email)
		}
		email = cleverID + "@clever.local"
	}
	name := asMap(cleverUser, "name")
	firstName := asString(name, "first")
	lastName := asString(name, "last")

	// 1. Extract the SIS ID
	var extractedSisID string

	// Check the root first (just in case they use older endpoints)
	extractedSisID = asString(cleverUser, "sis_id")

	// If it's not at the root, hunt for it inside the v3.0 'roles' object
	if extractedSisID == "" {
		if roles := asMap(cleverUser, "roles"); roles != nil {
			// Check common roles where a sis_id might live
			for _, roleName := range []string{"student", "teacher", "staff", "district_admin"} {
				if roleObj := asMap(roles, roleName); roleObj != nil {
					if sisID := asString(roleObj, "sis_id"); sisID != "" {
						extractedSisID = sisID
						break
					}
				}
			}
		}
	}

	// --- SHIFTED WIRETAP: HUNTING FOR ID 69 ---
	if extractedSisID == "69" {
		rawJSON, _ := json.MarshalIndent(cleverUser, "", "  ")
		log.Printf("\n=== WIRETAP: SETH SCHOEN (ID 69) ===\nRaw JSON: %s\n===============================\n", string(rawJSON))
	}

	// ------------------------

	// 2. Safely create a pointer for it
	var sisIDPtr *string
	if extractedSisID != "" {
		sisIDPtr = &extractedSisID
	}

	role := deriveLocalRoleFromClever(cleverUser, roleHint)

	var user User
	byCleverID := DB.Where("clever_user_id = ?", cleverID).Limit(1).Find(&user)
	if byCleverID.Error != nil {
		return User{}, byCleverID.Error
	}
	if byCleverID.RowsAffected == 0 {
		byEmail := DB.Where("email = ?", email).Limit(1).Find(&user)
		if byEmail.Error != nil {
			return User{}, byEmail.Error
		}
		if byEmail.RowsAffected == 0 {
			if role == "" {
				return User{}, errors.New("unable to determine clever user role")
			}
			cid := cleverID
			user = User{
				Email:        email,
				CleverUserID: &cid,
				FirstName:    firstName,
				LastName:     lastName,
				SisID:        sisIDPtr, // <--- Correctly pass the pointer here
				Role:         role,
			}
			if districtID != nil && *districtID != "" {
				did := *districtID
				user.CleverDistrictID = &did
			}
			if createErr := DB.Create(&user).Error; createErr != nil {
				return User{}, createErr
			}
			return user, nil
		}
	}

	// Update existing user
	user.Email = email
	user.FirstName = firstName
	user.LastName = lastName
	user.SisID = sisIDPtr // <--- Correctly pass the pointer here (Capitalized!)
	user.Role = mergeRole(user.Role, role)
	if user.CleverUserID == nil {
		cid := cleverID
		user.CleverUserID = &cid
	}
	if districtID != nil && *districtID != "" {
		did := *districtID
		user.CleverDistrictID = &did
	}
	if saveErr := DB.Save(&user).Error; saveErr != nil {
		return User{}, saveErr
	}
	return user, nil
}

func deriveLocalRoleFromClever(payload map[string]any, fallback string) string {
	candidates := collectCleverRoleCandidates(payload, fallback)
	return resolveRoleFromCandidates(candidates)
}

func collectCleverRoleCandidates(payload map[string]any, fallback string) []string {
	out := []string{}
	if trimmed := strings.TrimSpace(fallback); trimmed != "" {
		out = append(out, trimmed)
	}
	if v := strings.TrimSpace(asString(payload, "user_type")); v != "" {
		out = append(out, v)
	}
	if v := strings.TrimSpace(asString(payload, "role")); v != "" {
		out = append(out, v)
	}
	if v := strings.TrimSpace(asString(payload, "type")); v != "" {
		out = append(out, v)
	}

	if rolesMap := asMap(payload, "roles"); rolesMap != nil {
		for roleName := range rolesMap {
			out = append(out, strings.TrimSpace(roleName))
		}
	}

	if rawRoles, ok := payload["roles"].([]any); ok {
		for _, rawRole := range rawRoles {
			out = append(out, strings.TrimSpace(fmt.Sprint(rawRole)))
		}
	}
	return out
}

func resolveRoleFromCandidates(candidates []string) string {
	hasStudent := false
	hasTeacher := false
	hasSchoolAdmin := false
	hasDistrictAdmin := false

	for _, candidate := range candidates {
		switch candidate {
		case "student":
			hasStudent = true
		case "teacher":
			hasTeacher = true
		case "school_admin", "staff":
			hasSchoolAdmin = true
		case "district_admin":
			hasDistrictAdmin = true
		}
	}

	// Domain invariant: students are only students and cannot be teachers/admins.
	if hasStudent {
		return "student"
	}
	if hasDistrictAdmin {
		return "district_admin"
	}
	if hasSchoolAdmin {
		return "school_admin"
	}
	if hasTeacher {
		return "teacher"
	}
	return ""
}

func mergeRole(existingRole, newRole string) string {
	if newRole == "" {
		return existingRole
	}
	// Keep admin/teacher privilege level if we already have it.
	existingPriority := rolePriority(existingRole)
	newPriority := rolePriority(newRole)
	if existingPriority > newPriority {
		return existingRole
	}
	return newRole
}

func rolePriority(role string) int {
	switch role {
	case "district_admin":
		return 4
	case "school_admin":
		return 3
	case "teacher":
		return 2
	case "student":
		return 1
	default:
		return 0
	}
}

func (c *cleverAPIClient) getMe(accessToken string) (map[string]any, error) {
	resp, err := c.getJSON(accessToken, cleverAPIBaseURL+"/me")
	if err != nil {
		return nil, err
	}
	return unwrapCleverDataObject(resp), nil
}

func (c *cleverAPIClient) getUserByID(accessToken, userID string) (map[string]any, error) {
	resp, err := c.getJSON(accessToken, cleverAPIBaseURL+"/users/"+url.PathEscape(userID))
	if err != nil {
		return nil, err
	}
	return unwrapCleverDataObject(resp), nil
}

// getPaginatedList fetches all pages from a Clever list endpoint, following
// the links[rel=next] cursor until exhausted.
//
// Clever v3.0 link URIs can be either relative ("/v3.0/users?starting_after=…")
// or absolute ("https://api.clever.com/v3.0/users?starting_after=…") depending
// on the endpoint. We normalise both forms before requesting the next page.
func (c *cleverAPIClient) getPaginatedList(accessToken, initialEndpoint string) ([]map[string]any, error) {
	var all []map[string]any
	endpoint := initialEndpoint
	page := 0

	for endpoint != "" {
		page++
		resp, err := c.getJSON(accessToken, endpoint)
		if err != nil {
			// A mid-pagination error means we'd return a partial result, which
			// is worse than failing loudly — callers can retry the whole sync.
			return nil, fmt.Errorf("pagination error on page %d of %s: %w", page, initialEndpoint, err)
		}

		items := unwrapCleverDataArray(resp)
		all = append(all, items...)
		log.Printf("getPaginatedList: page %d — fetched %d items (total so far: %d) from %s", page, len(items), len(all), endpoint)

		endpoint = ""
		if links, ok := resp["links"].([]any); ok {
			for _, rawLink := range links {
				linkMap, ok := rawLink.(map[string]any)
				if !ok {
					continue
				}
				if asString(linkMap, "rel") != "next" {
					continue
				}
				uri := asString(linkMap, "uri")
				if uri == "" {
					break
				}
				// Normalise: if it's already absolute use it as-is,
				// otherwise prefix with the Clever API base host.
				if strings.HasPrefix(uri, "http://") || strings.HasPrefix(uri, "https://") {
					endpoint = uri
				} else {
					endpoint = "https://api.clever.com" + uri
				}
				break
			}
		}
	}

	log.Printf("getPaginatedList: completed — %d total items from %s", len(all), initialEndpoint)
	return all, nil
}

func (c *cleverAPIClient) getSections(accessToken string) ([]map[string]any, error) {
	return c.getPaginatedList(accessToken, cleverAPIBaseURL+"/sections?limit=100")
}

func (c *cleverAPIClient) getSectionsForUser(accessToken, userID string) ([]map[string]any, error) {
	endpoint := fmt.Sprintf("%s/users/%s/sections?limit=100", cleverAPIBaseURL, url.PathEscape(userID))
	return c.getPaginatedList(accessToken, endpoint)
}

func (c *cleverAPIClient) getUsersForSection(accessToken, sectionID, role string) ([]map[string]any, error) {
	values := url.Values{}
	values.Set("limit", "100")
	if role != "" {
		values.Set("role", role)
	}
	endpoint := fmt.Sprintf("%s/sections/%s/users?%s", cleverAPIBaseURL, url.PathEscape(sectionID), values.Encode())
	return c.getPaginatedList(accessToken, endpoint)
}

func (c *cleverAPIClient) getSchoolForSection(accessToken, sectionID string) (map[string]any, error) {
	endpoint := fmt.Sprintf("%s/sections/%s/school", cleverAPIBaseURL, url.PathEscape(sectionID))
	resp, err := c.getJSON(accessToken, endpoint)
	if err != nil {
		return nil, err
	}
	return unwrapCleverDataObject(resp), nil
}

func (c *cleverAPIClient) getJSON(accessToken, endpoint string) (map[string]any, error) {
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= http.StatusBadRequest {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("clever request failed %d: %s", resp.StatusCode, string(body))
	}

	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

func unwrapCleverDataObject(payload map[string]any) map[string]any {
	root := asMap(payload, "data")
	if root == nil {
		return map[string]any{}
	}
	if nested := asMap(root, "data"); nested != nil {
		return nested
	}
	return root
}

func unwrapCleverDataArray(payload map[string]any) []map[string]any {
	raw, ok := payload["data"].([]any)
	if !ok {
		return nil
	}
	items := make([]map[string]any, 0, len(raw))
	for _, entry := range raw {
		entryMap, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if nested := asMap(entryMap, "data"); nested != nil {
			items = append(items, nested)
			continue
		}
		items = append(items, entryMap)
	}
	return items
}

func asMap(source map[string]any, key string) map[string]any {
	raw, ok := source[key]
	if !ok {
		return nil
	}
	out, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	return out
}

func asString(source map[string]any, key string) string {
	if source == nil {
		return ""
	}
	raw, ok := source[key]
	if !ok || raw == nil {
		return ""
	}
	s, ok := raw.(string)
	if ok {
		return s
	}
	return fmt.Sprint(raw)
}

func stringPtr(value string) *string {
	if value == "" {
		return nil
	}
	v := value
	return &v
}

func stringPtrValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// isValidEmail returns true if s is a syntactically valid RFC 5322 email address.
// Uses the stdlib net/mail parser, which catches missing @, bare domains, etc.
func isValidEmail(s string) bool {
	if s == "" {
		return false
	}
	_, err := mail.ParseAddress(s)
	return err == nil
}

func exportDiagnosticJSON() {
	var users []User
	DB.Find(&users)

	var diagUsers []DiagnosticUser
	for _, u := range users {
		sis := ""
		if u.SisID != nil {
			sis = *u.SisID
		}
		clever := ""
		if u.CleverUserID != nil {
			clever = *u.CleverUserID
		}

		diagUsers = append(diagUsers, DiagnosticUser{
			CleverID:  clever,
			SisID:     sis,
			AppUserID: fmt.Sprintf("%d", u.ID),
			Email:     u.Email,
			Status:    u.Status,
		})
	}

	payload := map[string]any{
		"last_sync": time.Now().UTC().Format(time.RFC3339),
		"users":     diagUsers,
	}

	file, _ := json.MarshalIndent(payload, "", "  ")
	os.WriteFile("diagnostic.json", file, 0644)
}
