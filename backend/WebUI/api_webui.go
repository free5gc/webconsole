package WebUI

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	jsonpatch "github.com/evanphx/json-patch/v5"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/pkg/errors"
	"golang.org/x/crypto/bcrypt"

	"github.com/free5gc/openapi"
	"github.com/free5gc/openapi/models"
	"github.com/free5gc/webconsole/backend/internal/db"
	"github.com/free5gc/webconsole/backend/logger"
	"github.com/free5gc/webconsole/backend/webui_context"
)

// Security and configuration constants
const (
	DefaultBcryptCost  = 12
	JWTKeySize         = 256
	JWTExpirationHours = 24
)

var jwtKey = "" // for generating JWT

var httpsClient *http.Client

const (
	authClaimsContextKey = "authClaims"
	authTenantContextKey = "authTenantId"
	authAdminContextKey  = "authIsAdmin"
)

func init() {
	httpsClient = &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}
}

// Create Admin's Tenant & Account
func SetAdmin() {
	logger.InitLog.Infoln("Create tenant: admin")
	adminTenantData := db.Document{
		"tenantId":   uuid.Must(uuid.NewRandom()).String(),
		"tenantName": "admin",
	}

	logger.InitLog.Infoln("Create user: admin")
	hash, err := bcrypt.GenerateFromPassword([]byte("free5gc"), DefaultBcryptCost)
	if err != nil {
		logger.InitLog.Errorf("GenerateFromPassword err: %+v", err)
	}
	adminUserData := db.Document{
		"userId":            uuid.Must(uuid.NewRandom()).String(),
		"email":             "admin",
		"encryptedPassword": string(hash),
		// tenantId is filled in from the stored admin tenant by EnsureAdmin.
	}

	if err = dbOp().EnsureAdmin(context.Background(), adminTenantData, adminUserData); err != nil {
		logger.InitLog.Errorf("EnsureAdmin err: %+v", err)
	}
}

func InitJwtKey() error {
	randomBytes := make([]byte, JWTKeySize)
	_, err := rand.Read(randomBytes)
	if err != nil {
		return errors.Wrap(err, "Init JWT key error")
	} else {
		jwtKey = string(randomBytes)
	}
	return nil
}

func mapToByte(data map[string]interface{}) (ret []byte) {
	ret, err := json.Marshal(data)
	if err != nil {
		logger.ProcLog.Errorf("mapToByte err: %+v", err)
	}
	return
}

func sliceToByte(data []map[string]interface{}) (ret []byte) {
	ret, err := json.Marshal(data)
	if err != nil {
		logger.ProcLog.Errorf("sliceToByte err: %+v", err)
	}
	return
}

// toBsonM converts a struct to a document through JSON, so the stored field
// names follow the json tags (name kept from before the DB layer).
func toBsonM(data interface{}) (ret db.Document) {
	tmp, err := json.Marshal(data)
	if err != nil {
		logger.ProcLog.Errorf("toBsonM err: %+v", err)
	}
	err = json.Unmarshal(tmp, &ret)
	if err != nil {
		logger.ProcLog.Errorf("toBsonM err: %+v", err)
	}
	return
}

func toBsonA(data interface{}) (ret []interface{}) {
	tmp, err := json.Marshal(data)
	if err != nil {
		logger.ProcLog.Errorf("toBsonM err: %+v", err)
	}
	err = json.Unmarshal(tmp, &ret)
	if err != nil {
		logger.ProcLog.Errorf("toBsonM err: %+v", err)
	}
	return
}

func EscapeDnn(dnn string) string {
	return strings.ReplaceAll(dnn, ".", "_")
}

func UnescapeDnn(dnnKey string) string {
	return strings.ReplaceAll(dnnKey, "_", ".")
}

func setCorsHeader(c *gin.Context) {
	c.Writer.Header().Set("Access-Control-Allow-Origin", "*")
	c.Writer.Header().Set("Access-Control-Allow-Credentials", "true")
	c.Writer.Header().Set(
		"Access-Control-Allow-Headers",
		"Content-Type, Content-Length, Accept-Encoding, "+
			"X-CSRF-Token, Authorization, accept, origin, Cache-Control, X-Requested-With, Token",
	)
	c.Writer.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS, GET, PUT, PATCH, DELETE")
}

func getMsisdn(gpsis interface{}) string { // select first msisdn from gpsis
	msisdn := ""
	gpsisReflected := reflect.ValueOf(gpsis) // use reflect to range over interface{}
	for i := 0; i < gpsisReflected.Len(); i++ {
		gpsi := gpsisReflected.Index(i).Interface().(string) // transform type reflect.value to string
		if strings.HasPrefix(gpsi, "msisdn-") {              // check if gpsi contain prefix "msisdn-"
			msisdn = gpsi
		}
	}

	return msisdn
}

func gpsiToSupi(ctx context.Context, ueId string) string { // input ueId could be: IMSI, GPSI
	// If ueId is IMSI, immediately return IMSI without modify.
	// If ueId prefix is "msisdn-", it means that ueId now is GPSI (MSISDN), and we have to map to SUPI.
	if strings.HasPrefix(ueId, "msisdn-") {
		dbResult, err := orNil(dbOp().GetIdentityByGpsi(ctx, ueId))
		if err != nil {
			logger.ProcLog.Errorf("GetSupibyMsisdn err: %+v", err)
		}
		if dbResult != nil {
			ueId = dbResult["ueId"].(string)
		} else {
			// db cannot find a supi mapped to msisdn, return null string for error detection
			logger.ProcLog.Error("msisdn not found")
			return ""
		}
	}
	return ueId // This must match SUPI format
}

func sendResponseToClient(c *gin.Context, response *http.Response) {
	var jsonData interface{}
	err := json.NewDecoder(response.Body).Decode(&jsonData)
	if err != nil {
		logger.ProcLog.Errorf("sendResponseToClient err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}
	c.JSON(response.StatusCode, jsonData)
}

func sendResponseToClientFilterTenant(c *gin.Context, response *http.Response, tenantId string) {
	// Subscription data.
	amDataList, err := dbOp().ListAmDataByTenant(c.Request.Context(), tenantId)
	if err != nil {
		logger.ProcLog.Errorf("sendResponseToClientFilterTenant err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}

	tenantCheck := func(supi string) bool {
		for _, amData := range amDataList {
			if supi == amData["ueId"] {
				return true
			}
		}
		return false
	}

	// Response data.
	var jsonData interface{}
	err = json.NewDecoder(response.Body).Decode(&jsonData)
	if err != nil {
		logger.ProcLog.Errorf("sendResponseToClientFilterTenant err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}

	s := reflect.ValueOf(jsonData)
	if s.Kind() != reflect.Slice {
		c.JSON(response.StatusCode, jsonData)
		return
	}

	var sliceData []interface{}
	for i := 0; i < s.Len(); i++ {
		mapData := s.Index(i).Interface()
		m := reflect.ValueOf(mapData)
		for _, key := range m.MapKeys() {
			if key.String() == "Supi" {
				strct := m.MapIndex(key)
				if tenantCheck(strct.Interface().(string)) {
					sliceData = append(sliceData, mapData)
				}
			}
		}
	}

	c.JSON(response.StatusCode, sliceData)
}

type OAuth struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
}

type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func JWT(email, userId, tenantId string) string {
	token := jwt.New(jwt.SigningMethodHS256)

	claims := token.Claims.(jwt.MapClaims)
	claims["sub"] = userId
	claims["iat"] = time.Now()
	claims["exp"] = time.Now().Add(time.Hour * JWTExpirationHours).Unix()
	claims["email"] = email
	claims["tenantId"] = tenantId

	if jwtKey == "" {
		return ""
	}

	tokenString, err := token.SignedString([]byte(jwtKey))
	if err != nil {
		logger.ProcLog.Errorf("JWT err: %+v", err)
		return ""
	}

	return tokenString
}

func Login(c *gin.Context) {
	setCorsHeader(c)

	login := LoginRequest{}
	err := json.NewDecoder(c.Request.Body).Decode(&login)
	if err != nil {
		logger.ProcLog.Warnln("JSON decode error", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}

	userData, err := orNil(dbOp().GetUserByEmail(c.Request.Context(), login.Username))
	if err != nil {
		logger.ProcLog.Errorf("Login err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}

	if len(userData) == 0 {
		logger.ProcLog.Warnln("Can't find user email", login.Username)
		c.JSON(http.StatusForbidden, gin.H{})
		return
	}

	hash := userData["encryptedPassword"].(string)

	err = bcrypt.CompareHashAndPassword([]byte(hash), []byte(login.Password))
	if err != nil {
		logger.ProcLog.Warnln("Password incorrect", login.Username)
		c.JSON(http.StatusForbidden, gin.H{})
		return
	}

	userId := userData["userId"].(string)
	tenantId := userData["tenantId"].(string)

	logger.ProcLog.Infoln("Login success {",
		"username:", login.Username,
		", userid:", userId,
		", tenantid:", tenantId,
		"}")

	token := JWT(login.Username, userId, tenantId)
	if token == "" {
		logger.ProcLog.Errorln("token is empty")
	}

	oauth := OAuth{}
	oauth.AccessToken = token
	c.JSON(http.StatusOK, oauth)
}

// Placeholder to handle logout.
func Logout(c *gin.Context) {
	setCorsHeader(c)
	// Needs to invalidate access_token.
	c.JSON(http.StatusOK, gin.H{})
}

type AuthSub struct {
	WebAuthenticationSubscription
	TenantId string `json:"tenantId" bson:"tenantId"`
}

// Parse JWT
func ParseJWT(tokenStr string) (jwt.MapClaims, error) {
	if tokenStr == "" {
		return nil, fmt.Errorf("no token in header")
	}

	token, err := jwt.Parse(tokenStr, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}

		// Tolerance for User's Time quicker than Server's time
		if mapClaims, ok := token.Claims.(jwt.MapClaims); ok {
			delete(mapClaims, "iat")
		}
		return []byte(jwtKey), nil
	})
	if err != nil {
		return nil, errors.Wrap(err, "ParseJWT error")
	}
	if token == nil || !token.Valid {
		return nil, fmt.Errorf("invalid token")
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return nil, fmt.Errorf("invalid token claims")
	}

	return claims, nil
}

func getClaimString(claims jwt.MapClaims, key string) (string, bool) {
	value, ok := claims[key]
	if !ok {
		return "", false
	}

	stringValue, ok := value.(string)
	if !ok || stringValue == "" {
		return "", false
	}

	return stringValue, true
}

func claimsFromContext(c *gin.Context) (jwt.MapClaims, bool) {
	value, exists := c.Get(authClaimsContextKey)
	if !exists {
		return nil, false
	}

	claims, ok := value.(jwt.MapClaims)
	return claims, ok
}

func getAuthenticatedClaims(c *gin.Context) (jwt.MapClaims, error) {
	if claims, ok := claimsFromContext(c); ok {
		return claims, nil
	}

	return ParseJWT(c.GetHeader("Token"))
}

func isAdminClaims(claims jwt.MapClaims) bool {
	email, ok := getClaimString(claims, "email")
	return ok && email == "admin"
}

func AuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Method == http.MethodOptions ||
			(c.Request.Method == http.MethodPost && c.Request.URL.Path == "/api/login") {
			c.Next()
			return
		}

		claims, err := ParseJWT(c.GetHeader("Token"))
		if err != nil {
			logger.ProcLog.Errorln(err.Error())
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"cause": "Illegal Token"})
			return
		}

		tenantId, ok := getClaimString(claims, "tenantId")
		if !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"cause": "Illegal Token"})
			return
		}

		c.Set(authClaimsContextKey, claims)
		c.Set(authTenantContextKey, tenantId)
		c.Set(authAdminContextKey, isAdminClaims(claims))
		c.Next()
	}
}

// Check of admin user. This should be done with proper JWT token.
func CheckAuth(c *gin.Context) bool {
	if isAdmin, exists := c.Get(authAdminContextKey); exists {
		if isAdminBool, ok := isAdmin.(bool); ok {
			return isAdminBool
		}
	}

	claims, err := getAuthenticatedClaims(c)
	if err != nil {
		return false
	}
	return isAdminClaims(claims)
}

// Tenant ID
func GetTenantId(c *gin.Context) (string, error) {
	if tenantId, exists := c.Get(authTenantContextKey); exists {
		if tenantIdString, ok := tenantId.(string); ok && tenantIdString != "" {
			return tenantIdString, nil
		}
	}

	claims, err := getAuthenticatedClaims(c)
	if err != nil {
		return "", errors.Wrap(err, "GetTenantId error")
	}

	tenantId, ok := getClaimString(claims, "tenantId")
	if !ok {
		return "", fmt.Errorf("tenantId not found in token")
	}

	return tenantId, nil
}

// Tenant
func GetTenants(c *gin.Context) {
	setCorsHeader(c)

	if !CheckAuth(c) {
		c.JSON(http.StatusUnauthorized, gin.H{"cause": "Illegal Token"})
		return
	}

	tenantDataInterface, err := dbOp().ListTenants(c.Request.Context())
	if err != nil {
		logger.ProcLog.Errorf("GetTenants err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}
	var tenantData []Tenant
	err = json.Unmarshal(sliceToByte(tenantDataInterface), &tenantData)
	if err != nil {
		logger.ProcLog.Errorf("GetTenants err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}
	c.JSON(http.StatusOK, tenantData)
}

func GetTenantByID(c *gin.Context) {
	setCorsHeader(c)

	if !CheckAuth(c) {
		c.JSON(http.StatusUnauthorized, gin.H{"cause": "Illegal Token"})
		return
	}

	tenantId := c.Param("tenantId")

	tenantDataInterface, err := orNil(dbOp().GetTenant(c.Request.Context(), tenantId))
	if err != nil {
		logger.ProcLog.Errorf("GetTenantByID err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}
	if len(tenantDataInterface) == 0 {
		c.JSON(http.StatusNotFound, gin.H{})
		return
	}

	var tenantData Tenant
	err = json.Unmarshal(mapToByte(tenantDataInterface), &tenantData)
	if err != nil {
		logger.ProcLog.Errorf("GetTenantByID err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}
	c.JSON(http.StatusOK, tenantData)
}

func PostTenant(c *gin.Context) {
	setCorsHeader(c)

	if !CheckAuth(c) {
		c.JSON(http.StatusUnauthorized, gin.H{"cause": "Illegal Token"})
		return
	}

	var tenantData Tenant
	if err := c.ShouldBindJSON(&tenantData); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{})
		return
	}

	// fmt.Println("in Post Tenant")
	if tenantData.TenantId == "" {
		tenantData.TenantId = uuid.Must(uuid.NewRandom()).String()
	}

	tenantBsonM := toBsonM(tenantData)
	if err := dbOp().PutTenant(c.Request.Context(), tenantData.TenantId, tenantBsonM); err != nil {
		logger.ProcLog.Errorf("PostTenant err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}

	c.JSON(http.StatusOK, tenantData)
}

func PutTenantByID(c *gin.Context) {
	setCorsHeader(c)

	if !CheckAuth(c) {
		c.JSON(http.StatusUnauthorized, gin.H{"cause": "Illegal Token"})
		return
	}

	tenantId := c.Param("tenantId")

	tenantDataInterface, err := orNil(dbOp().GetTenant(c.Request.Context(), tenantId))
	if err != nil {
		logger.ProcLog.Errorf("PutTenantByID err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}
	if len(tenantDataInterface) == 0 {
		c.JSON(http.StatusNotFound, gin.H{})
		return
	}

	var tenantData Tenant
	if err = c.ShouldBindJSON(&tenantData); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{})
		return
	}
	tenantData.TenantId = tenantId

	tenantBsonM := toBsonM(tenantData)
	if err_post := dbOp().PutTenant(c.Request.Context(), tenantId, tenantBsonM); err_post != nil {
		logger.ProcLog.Errorf("PutTenantByID err: %+v", err_post)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}

	c.JSON(http.StatusOK, gin.H{})
}

func DeleteTenantByID(c *gin.Context) {
	setCorsHeader(c)

	if !CheckAuth(c) {
		c.JSON(http.StatusUnauthorized, gin.H{"cause": "Illegal Token"})
		return
	}

	tenantId := c.Param("tenantId")

	if err := dbOp().DeleteTenant(c.Request.Context(), tenantId); err != nil {
		logger.ProcLog.Errorf("DeleteTenantByID err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}

	c.JSON(http.StatusOK, gin.H{})
}

// Utility function.
func GetTenantById(ctx context.Context, tenantId string) map[string]interface{} {
	tenantData, err := orNil(dbOp().GetTenant(ctx, tenantId))
	if err != nil {
		logger.ProcLog.Errorf("GetTenantById err: %+v", err)
		return nil
	}
	return tenantData
}

// Users
func GetUsers(c *gin.Context) {
	setCorsHeader(c)

	if !CheckAuth(c) {
		c.JSON(http.StatusUnauthorized, gin.H{"cause": "Illegal Token"})
		return
	}

	tenantId := c.Param("tenantId")
	if len(GetTenantById(c.Request.Context(), tenantId)) == 0 {
		c.JSON(http.StatusNotFound, gin.H{})
		return
	}

	userDataInterface, err := dbOp().ListUsers(c.Request.Context(), tenantId)
	if err != nil {
		logger.ProcLog.Errorf("GetUsers err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}

	var userData []User
	err = json.Unmarshal(sliceToByte(userDataInterface), &userData)
	if err != nil {
		logger.ProcLog.Errorf("GetUsers err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}

	for pos := range userData {
		userData[pos].EncryptedPassword = ""
	}

	c.JSON(http.StatusOK, userData)
}

func GetUserByID(c *gin.Context) {
	setCorsHeader(c)

	if !CheckAuth(c) {
		c.JSON(http.StatusUnauthorized, gin.H{"cause": "Illegal Token"})
		return
	}

	tenantId := c.Param("tenantId")
	if len(GetTenantById(c.Request.Context(), tenantId)) == 0 {
		c.JSON(http.StatusNotFound, gin.H{})
		return
	}
	userId := c.Param("userId")

	userDataInterface, err := orNil(dbOp().GetUser(c.Request.Context(), tenantId, userId))
	if err != nil {
		logger.ProcLog.Errorf("GetUserByID err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}
	if len(userDataInterface) == 0 {
		c.JSON(http.StatusNotFound, gin.H{})
		return
	}

	var userData User
	err = json.Unmarshal(mapToByte(userDataInterface), &userData)
	if err != nil {
		logger.ProcLog.Errorf("GetUserByID err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}

	userData.EncryptedPassword = ""

	c.JSON(http.StatusOK, userData)
}

func PostUserByID(c *gin.Context) {
	setCorsHeader(c)

	if !CheckAuth(c) {
		c.JSON(http.StatusUnauthorized, gin.H{"cause": "Illegal Token"})
		return
	}

	tenantId := c.Param("tenantId")
	if len(GetTenantById(c.Request.Context(), tenantId)) == 0 {
		c.JSON(http.StatusNotFound, gin.H{})
		return
	}

	var userData User
	if err := c.ShouldBindJSON(&userData); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{})
		return
	}

	userWithEmailData, err := orNil(dbOp().GetUserByEmail(c.Request.Context(), userData.Email))
	if err != nil {
		logger.ProcLog.Errorf("PostUserByID err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}
	if len(userWithEmailData) != 0 {
		logger.ProcLog.Warnln("Email already exists", userData.Email)
		c.JSON(http.StatusForbidden, gin.H{})
		return
	}

	userData.TenantId = tenantId
	userData.UserId = uuid.Must(uuid.NewRandom()).String()
	hash, err := bcrypt.GenerateFromPassword([]byte(userData.EncryptedPassword), DefaultBcryptCost)
	if err != nil {
		logger.ProcLog.Errorf("PostUserByID err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}
	userData.EncryptedPassword = string(hash)

	userBsonM := toBsonM(userData)
	if err_post := dbOp().PutUser(
		c.Request.Context(), userData.TenantId, userData.UserId, userBsonM); err_post != nil {
		logger.ProcLog.Errorf("PostUserByID err: %+v", err_post)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}

	c.JSON(http.StatusOK, userData)
}

func PutUserByID(c *gin.Context) {
	setCorsHeader(c)

	if !CheckAuth(c) {
		c.JSON(http.StatusUnauthorized, gin.H{"cause": "Illegal Token"})
		return
	}

	tenantId := c.Param("tenantId")
	if len(GetTenantById(c.Request.Context(), tenantId)) == 0 {
		c.JSON(http.StatusNotFound, gin.H{})
		return
	}
	userId := c.Param("userId")

	var newUserData User
	if err := c.ShouldBindJSON(&newUserData); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{})
		return
	}

	userDataInterface, err := orNil(dbOp().GetUser(c.Request.Context(), tenantId, userId))
	if err != nil {
		logger.ProcLog.Errorf("PutUserByID err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}
	if len(userDataInterface) == 0 {
		c.JSON(http.StatusNotFound, gin.H{})
		return
	}

	var userData User
	err = json.Unmarshal(mapToByte(userDataInterface), &userData)
	if err != nil {
		logger.ProcLog.Errorf("PutUserByID err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}

	if newUserData.Email != "" && newUserData.Email != userData.Email {
		sameEmailInterface, err_get := orNil(dbOp().GetUserByEmail(c.Request.Context(), newUserData.Email))
		if err_get != nil {
			logger.ProcLog.Errorf("PutUserByID err: %+v", err_get)
			c.JSON(http.StatusInternalServerError, gin.H{})
			return
		}
		if len(sameEmailInterface) != 0 {
			c.JSON(http.StatusBadRequest, gin.H{})
			return
		}
		userData.Email = newUserData.Email
	}

	if newUserData.EncryptedPassword != "" {
		hash, err_gen := bcrypt.GenerateFromPassword([]byte(newUserData.EncryptedPassword), DefaultBcryptCost)
		if err_gen != nil {
			logger.ProcLog.Errorf("PutUserByID err: %+v", err_gen)
			c.JSON(http.StatusInternalServerError, gin.H{})
			return
		}
		userData.EncryptedPassword = string(hash)
	}

	userBsonM := toBsonM(userData)
	if err_post := dbOp().PutUser(c.Request.Context(), tenantId, userId, userBsonM); err_post != nil {
		logger.ProcLog.Errorf("PutUserByID err: %+v", err_post)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}

	c.JSON(http.StatusOK, userData)
}

func DeleteUserByID(c *gin.Context) {
	setCorsHeader(c)

	if !CheckAuth(c) {
		c.JSON(http.StatusUnauthorized, gin.H{"cause": "Illegal Token"})
		return
	}

	tenantId := c.Param("tenantId")
	if len(GetTenantById(c.Request.Context(), tenantId)) == 0 {
		c.JSON(http.StatusNotFound, gin.H{})
		return
	}
	userId := c.Param("userId")

	if err := dbOp().DeleteUser(c.Request.Context(), tenantId, userId); err != nil {
		logger.ProcLog.Errorf("DeleteUserByID err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}

	c.JSON(http.StatusOK, gin.H{})
}

// Get all subscribers list
func GetSubscribers(c *gin.Context) {
	setCorsHeader(c)

	logger.ProcLog.Infoln("Get All Subscribers List")

	userTenantId, err := GetTenantId(c)
	if err != nil {
		logger.ProcLog.Errorln(err.Error())
		c.JSON(http.StatusUnauthorized, gin.H{
			"cause": "Illegal Token (Relogin required)!",
		})
		return
	}

	isAdmin := CheckAuth(c)

	subsList := make([]SubsListIE, 0)
	entries, err := dbOp().ListSubscribers(c.Request.Context())
	if err != nil {
		logger.ProcLog.Errorf("GetSubscribers err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}

	for _, entry := range entries {
		amData := entry.AmData
		ueId := amData["ueId"]
		servingPlmnId := amData["servingPlmnId"]
		gpsi := getMsisdn(amData["gpsis"])
		tenantId := amData["tenantId"]

		var authSubsData AuthSub
		if err = json.Unmarshal(mapToByte(entry.WebAuthenticationSubscription), &authSubsData); err != nil {
			logger.ProcLog.Errorf("GetSubscribers err: %+v", err)
			c.JSON(http.StatusInternalServerError, gin.H{})
			return
		}

		if isAdmin || userTenantId == tenantId {
			tmp := SubsListIE{
				PlmnID: servingPlmnId.(string),
				UeId:   ueId.(string),
				Gpsi:   gpsi,
			}
			subsList = append(subsList, tmp)
		}
	}

	c.JSON(http.StatusOK, subsList)
}

func getSubscriberAMData(
	ctx context.Context, ueId string, servingPlmnId string,
) (map[string]interface{}, error) {
	return orNil(dbOp().GetAmData(ctx,
		db.SubscriberKey{UeId: ueId, ServingPlmnId: servingPlmnId}))
}

func subscriberTenantID(amData map[string]interface{}) (string, bool) {
	if len(amData) == 0 {
		return "", false
	}

	tenantId, ok := amData["tenantId"].(string)
	return tenantId, ok && tenantId != ""
}

func canAccessSubscriberTenant(c *gin.Context, tenantId string) bool {
	if CheckAuth(c) {
		return true
	}
	if tenantId == "" {
		return false
	}

	userTenantId, err := GetTenantId(c)
	if err != nil {
		logger.ProcLog.Errorln(err.Error())
		return false
	}

	return userTenantId == tenantId
}

func requireSubscriberAccess(c *gin.Context, ueId string, servingPlmnId string) (map[string]interface{}, bool) {
	amData, err := getSubscriberAMData(c.Request.Context(), ueId, servingPlmnId)
	if err != nil {
		logger.ProcLog.Errorf("requireSubscriberAccess err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return nil, false
	}
	if len(amData) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"cause": "subscriber does not exist"})
		return nil, false
	}

	tenantId, _ := subscriberTenantID(amData)
	if !canAccessSubscriberTenant(c, tenantId) {
		c.JSON(http.StatusForbidden, gin.H{"cause": "Forbidden"})
		return nil, false
	}

	return amData, true
}

func authorizeSubscriberIfExists(
	c *gin.Context,
	ueId string,
	servingPlmnId string,
) (map[string]interface{}, bool, bool) {
	amData, err := getSubscriberAMData(c.Request.Context(), ueId, servingPlmnId)
	if err != nil {
		logger.ProcLog.Errorf("authorizeSubscriberIfExists err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return nil, false, false
	}
	if len(amData) == 0 {
		return nil, false, true
	}

	tenantId, _ := subscriberTenantID(amData)
	if !canAccessSubscriberTenant(c, tenantId) {
		c.JSON(http.StatusForbidden, gin.H{"cause": "Forbidden"})
		return nil, true, false
	}

	return amData, true, true
}

func claimsWithTenant(claims jwt.MapClaims, tenantId string) jwt.MapClaims {
	if tenantId == "" {
		return claims
	}

	scopedClaims := make(jwt.MapClaims, len(claims))
	for key, value := range claims {
		scopedClaims[key] = value
	}
	scopedClaims["tenantId"] = tenantId
	return scopedClaims
}

// Get subscriber by IMSI(ueId) and PlmnID(servingPlmnId)
func GetSubscriberByID(c *gin.Context) {
	setCorsHeader(c)

	logger.ProcLog.Infoln("Get One Subscriber Data")

	if _, err := getAuthenticatedClaims(c); err != nil {
		logger.ProcLog.Errorln(err.Error())
		c.JSON(http.StatusUnauthorized, gin.H{
			"cause": "Illegal Token (Relogin required)!",
		})
		return
	}

	var subsData SubsData

	ueId := c.Param("ueId")
	ueId = gpsiToSupi(c.Request.Context(), ueId)
	servingPlmnId := c.Param("servingPlmnId")
	// checking whether gpsi is successfully transformed to supi or not
	if ueId == "" {
		logger.ProcLog.Errorf("GetSubscriberByID err: gpsi does not exists")
		c.JSON(http.StatusNotFound, gin.H{
			"cause": "gpsi does not exists",
		})
		return
	}
	amDataDataInterface, ok := requireSubscriberAccess(c, ueId, servingPlmnId)
	if !ok {
		return
	}

	stored, err := dbOp().GetSubscriber(c.Request.Context(),
		db.SubscriberKey{UeId: ueId, ServingPlmnId: servingPlmnId})
	if err != nil {
		logger.ProcLog.Errorf("GetSubscriberByID err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}
	authSubsDataInterface := stored.WebAuthenticationSubscription
	smDataDataInterface := stored.SmData
	smfSelDataInterface := stored.SmfSelectionData
	amPolicyDataInterface := stored.AmPolicyData
	smPolicyDataInterface := stored.SmPolicyData
	flowRuleDataInterface := stored.FlowRules
	qosFlowInterface := stored.QosFlows
	chargingDatasInterface := stored.ChargingData

	var authSubsData WebAuthenticationSubscription
	if err = json.Unmarshal(mapToByte(authSubsDataInterface), &authSubsData); err != nil {
		logger.ProcLog.Errorf("GetSubscriberByID err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}
	var amDataData models.Udr_DR_AccessAndMobilitySubscriptionData
	if err = json.Unmarshal(mapToByte(amDataDataInterface), &amDataData); err != nil {
		logger.ProcLog.Errorf("GetSubscriberByID err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}
	var smDataData []models.Udm_SDM_SessionManagementSubscriptionData
	if err = json.Unmarshal(sliceToByte(smDataDataInterface), &smDataData); err != nil {
		logger.ProcLog.Errorf("GetSubscriberByID err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}
	var smfSelData models.Udr_DR_SmfSelectionSubscriptionData
	if err = json.Unmarshal(mapToByte(smfSelDataInterface), &smfSelData); err != nil {
		logger.ProcLog.Errorf("GetSubscriberByID err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}
	var amPolicyData models.Udr_DR_AmPolicyData
	if err = json.Unmarshal(mapToByte(amPolicyDataInterface), &amPolicyData); err != nil {
		logger.ProcLog.Errorf("GetSubscriberByID err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}
	var smPolicyData models.Udr_DR_SmPolicyData
	if err = json.Unmarshal(mapToByte(smPolicyDataInterface), &smPolicyData); err != nil {
		logger.ProcLog.Errorf("GetSubscriberByID err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}
	var flowRules []FlowRule
	if err = json.Unmarshal(sliceToByte(flowRuleDataInterface), &flowRules); err != nil {
		logger.ProcLog.Errorf("GetSubscriberByID err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}
	var qosFlows []QosFlow
	if err = json.Unmarshal(sliceToByte(qosFlowInterface), &qosFlows); err != nil {
		logger.ProcLog.Errorf("GetSubscriberByID err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}
	var chargingDatas []ChargingData
	if err = json.Unmarshal(sliceToByte(chargingDatasInterface), &chargingDatas); err != nil {
		logger.ProcLog.Errorf("GetSubscriberByID err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}

	if flowRules == nil {
		flowRules = make([]FlowRule, 0)
	}
	if qosFlows == nil {
		qosFlows = make([]QosFlow, 0)
	}
	if chargingDatas == nil {
		chargingDatas = make([]ChargingData, 0)
	}

	for key, SnssaiData := range smPolicyData.SmPolicySnssaiData {
		tmpSmPolicyDnnData := make(map[string]models.Udr_DR_SmPolicyDnnData)
		for escapedDnn, dnn := range SnssaiData.SmPolicyDnnData {
			dnnKey := UnescapeDnn(escapedDnn)
			tmpSmPolicyDnnData[dnnKey] = dnn
		}
		SnssaiData.SmPolicyDnnData = tmpSmPolicyDnnData
		smPolicyData.SmPolicySnssaiData[key] = SnssaiData
	}

	subsData = SubsData{
		PlmnID:                            servingPlmnId,
		UeId:                              ueId,
		WebAuthenticationSubscription:     authSubsData,
		AccessAndMobilitySubscriptionData: amDataData,
		SessionManagementSubscriptionData: smDataData,
		SmfSelectionSubscriptionData:      smfSelData,
		AmPolicyData:                      amPolicyData,
		SmPolicyData:                      smPolicyData,
		FlowRules:                         flowRules,
		QosFlows:                          qosFlows,
		ChargingDatas:                     chargingDatas,
	}

	c.JSON(http.StatusOK, subsData)
}

// Reject invalid input before any subscriber collections are changed.
func validateSubscriberSMPolicyForWrite(c *gin.Context, subs *SubsData) bool {
	if subs.SmPolicyData.SmPolicySnssaiData == nil {
		return true
	}
	entries := make(map[string]models.Udr_DR_SmPolicySnssaiData, len(subs.SmPolicyData.SmPolicySnssaiData))
	var err error
	for _, entry := range subs.SmPolicyData.SmPolicySnssaiData {
		if entry.Snssai == nil {
			err = fmt.Errorf("SM policy entry is missing snssai")
			break
		}
		var key string
		key, err = openapi.SnssaiModelsToMapKey(*entry.Snssai)
		if err != nil {
			break
		}
		if previous, ok := entries[key]; ok &&
			(!reflect.DeepEqual(previous.SmPolicyDnnData, entry.SmPolicyDnnData) ||
				!reflect.DeepEqual(previous.UeSliceMbr, entry.UeSliceMbr)) {
			err = fmt.Errorf("conflicting SM policy entries for %q", key)
			break
		}
		entries[key] = entry
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"cause": err.Error()})
		return false
	}
	subs.SmPolicyData.SmPolicySnssaiData = entries
	return true
}

// Merge in canonical key space before writing the resulting map with $set.
// Merging new keys directly into the legacy map would retain aliases and can
// mix different slices (e.g. legacy hex "10" and canonical decimal "10").
// Omitted slices, DNNs and policy fields retain PATCH semantics.
func smPolicyUpdate(stored map[string]interface{}, incoming models.Udr_DR_SmPolicyData) (
	map[string]interface{}, error,
) {
	patch := toBsonM(incoming)
	if incoming.SmPolicySnssaiData == nil {
		return patch, nil
	}
	raw, err := json.Marshal(stored)
	if err != nil {
		return nil, err
	}
	var previous models.Udr_DR_SmPolicyData
	if err = json.Unmarshal(raw, &previous); err != nil {
		return nil, err
	}
	// Rebuild both maps from their entries before applying PATCH fields.
	for _, data := range []*models.Udr_DR_SmPolicyData{&previous, &incoming} {
		if data.SmPolicySnssaiData == nil {
			continue
		}
		entries := make(map[string]models.Udr_DR_SmPolicySnssaiData, len(data.SmPolicySnssaiData))
		for _, entry := range data.SmPolicySnssaiData {
			if entry.Snssai == nil {
				return nil, fmt.Errorf("SM policy entry is missing snssai")
			}
			key, keyErr := openapi.SnssaiModelsToMapKey(*entry.Snssai)
			if keyErr != nil {
				return nil, keyErr
			}
			if existing, ok := entries[key]; ok &&
				(!reflect.DeepEqual(existing.SmPolicyDnnData, entry.SmPolicyDnnData) ||
					!reflect.DeepEqual(existing.UeSliceMbr, entry.UeSliceMbr)) {
				return nil, fmt.Errorf("conflicting SM policy entries for %q", key)
			}
			entries[key] = entry
		}
		data.SmPolicySnssaiData = entries
	}
	oldEntries := previous.SmPolicySnssaiData
	newEntries := incoming.SmPolicySnssaiData
	for key, entry := range newEntries {
		if entry.SmPolicyDnnData != nil {
			dnns := make(map[string]models.Udr_DR_SmPolicyDnnData, len(entry.SmPolicyDnnData))
			for dnn, data := range entry.SmPolicyDnnData {
				dnns[EscapeDnn(dnn)] = data
			}
			entry.SmPolicyDnnData = dnns
			newEntries[key] = entry
		}
	}
	base := make(map[string]interface{}, len(stored))
	for key, value := range stored {
		base[key] = value
	}
	base["smPolicySnssaiData"] = oldEntries
	patch["smPolicySnssaiData"] = newEntries
	oldJSON, err := json.Marshal(base)
	if err != nil {
		return nil, err
	}
	newJSON, err := json.Marshal(patch)
	if err != nil {
		return nil, err
	}
	merged, err := jsonpatch.MergePatch(oldJSON, newJSON)
	if err != nil {
		return nil, err
	}
	var result map[string]interface{}
	if err = json.Unmarshal(merged, &result); err != nil {
		return nil, err
	}
	return result, nil
}

// Post subscriber by IMSI(ueId) and PlmnID(servingPlmnId)
// PostSubscriberByID godoc
// @Summary     CreateSubscriberByID
// @Description Create subscriber by IMSI(ueId) and PlmnID(servingPlmnId)
// @Accept       json
// @Produce      json
// @Param ueId path string true "imsi"
// @Param servingPlmnId path string true "servingPlmnId"
// @Param subdata body SubsData true "sub data"
// @Success      201 "Create subscription success"
// @Failure 400 {object} HTTPError "JSON format incorrect"
// @Router  /subscriber/{ueId}/{servingPlmnId}/{userNumber} [post]
func PostSubscriberByID(c *gin.Context) {
	setCorsHeader(c)
	logger.ProcLog.Infoln("Post One Subscriber Data")

	claims, err := getAuthenticatedClaims(c)
	if err != nil {
		logger.ProcLog.Errorln(err.Error())
		c.JSON(http.StatusUnauthorized, gin.H{
			"cause": "Illegal Token (Relogin required)!",
		})
		return
	}

	var subsData SubsData
	err = c.ShouldBindJSON(&subsData)
	if err != nil {
		logger.ProcLog.Errorf("PostSubscriberByID err: %v", err)
		c.JSON(http.StatusBadRequest, gin.H{
			"cause": "JSON format incorrect",
		})
		return
	}
	ueId := strings.Split(c.Param("ueId"), "-")[1]
	servingPlmnId := c.Param("servingPlmnId")
	userNumber := c.Param("userNumber")
	if userNumber == "" {
		userNumber = "1"
	}
	userNumberTemp, err := strconv.Atoi(userNumber)
	if err != nil {
		logger.ProcLog.Errorf("PostSubscriberByID err: %+v", err)
		c.JSON(http.StatusBadRequest, gin.H{
			"cause": "userNumber format incorrect",
		})
		return
	}
	gpsi := getMsisdn(toBsonM(subsData.AccessAndMobilitySubscriptionData)["gpsis"])
	gpsiInt := 0
	if gpsi != "" {
		if len(gpsi) > 7 && gpsi[:7] == "msisdn-" { // case: MSISDN
			gpsiInt, err = strconv.Atoi(gpsi[7:])
		}

		if err != nil {
			logger.ProcLog.Errorf("PostSubscriberByID err: %+v", err)
			c.JSON(http.StatusBadRequest, gin.H{
				"cause": "gpsi format incorrect (now only support MSISDN format)",
			})
			return
		}
	}

	ueIdTemp, err := strconv.Atoi(ueId)
	if err != nil {
		logger.ProcLog.Errorf("PostSubscriberByID err: %+v", err)
		c.JSON(http.StatusBadRequest, gin.H{
			"cause": "ueId format incorrect",
		})
		return
	}

	if !validateSubscriberStaticIPsForWrite(c, &subsData, getDnnStaticIpPools) {
		return
	}
	if !validateSubscriberSMPolicyForWrite(c, &subsData) {
		return
	}

	for i := 0; i < userNumberTemp; i++ {
		ueId = fmt.Sprintf("imsi-%015d", ueIdTemp)
		if gpsiInt != 0 {
			if !validate(c.Request.Context(), ueId, gpsi) {
				logger.ProcLog.Errorf("duplicate gpsi: %v", gpsi)
				c.JSON(http.StatusBadRequest, gin.H{
					"cause": "duplicate gpsi",
				})
				return
			}
			gpsiInt += 1
		}
		ueIdTemp += 1

		subsData.AccessAndMobilitySubscriptionData.Gpsis[0] = gpsi
		// create a msisdn-supi map
		logger.ProcLog.Infof("PostSubscriberByID gpsi: %+v", subsData.AccessAndMobilitySubscriptionData.Gpsis[0])
		identityDataOperation(c.Request.Context(), ueId, gpsi, "post")

		// Lookup same UE ID of other tenant's subscription.
		if claims != nil {
			authSubsDataInterface, err_get := orNil(
				dbOp().GetWebAuthenticationSubscription(c.Request.Context(), ueId))
			if err_get != nil {
				logger.ProcLog.Errorf("PostSubscriberByID err: %+v", err_get)
				c.JSON(http.StatusInternalServerError, gin.H{})
				return
			}
			if len(authSubsDataInterface) > 0 {
				c.JSON(http.StatusConflict, gin.H{"cause": ueId + " already exists"})
				return
			}
		}
		dbOperation(c.Request.Context(), ueId, servingPlmnId, "post", &subsData, nil, claims, false)
	}
	c.JSON(http.StatusCreated, gin.H{})
}

// ctfang

func validate(ctx context.Context, supi string, gpsi string) bool {
	// If GPSI is empty, skip to check it.
	if gpsi == "msisdn-" {
		return true
	}
	identityData, err := orNil(dbOp().GetIdentityByGpsi(ctx, gpsi))
	if err != nil {
		logger.ProcLog.Errorf("GetSubscriberByID err: %+v", err)
	}
	if identityData != nil && identityData["ueId"] != supi {
		return false
	} else {
		return true
	}
}

func identityDataOperation(ctx context.Context, supi string, gpsi string, method string) {
	if method == "put" || method == "post" {
		if gpsi != "" {
			if err := dbOp().PutIdentityData(ctx, supi, gpsi); err != nil {
				logger.ProcLog.Errorf("PutIdentityData err: %+v", err)
			}
		} else {
			// delete
			if err := dbOp().DeleteIdentityData(ctx, supi); err != nil {
				logger.ProcLog.Errorf("DeleteIdentityData err: %+v", err)
			}
		}
	}
}

func sendRechargeNotification(ueId string, rg int32) {
	logger.ProcLog.Infoln("Send Notification to CHF due to quota change")
	webuiSelf := webui_context.GetSelf()
	webuiSelf.UpdateNfProfiles()

	requestUri := fmt.Sprintf("%s/nchf-convergedcharging/v3/recharging/%s?ratingGroup=%d",
		"http://127.0.0.113:8000", ueId, rg)
	ctx, pd, tokenErr := webuiSelf.GetTokenCtx(
		models.Nrf_NFMgmt_ServiceName_NCHF_CONVERGEDCHARGING, models.Nrf_NFMgmt_NFType_CHF)
	if tokenErr != nil {
		logger.ProcLog.Errorf("GetTokenCtx for CHF recharge err: %+v", pd)
		return
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, requestUri, nil)
	if err != nil {
		logger.ProcLog.Error(err)
		return
	}
	defer func() {
		if req.Body != nil {
			if closeErr := req.Body.Close(); closeErr != nil {
				logger.ProcLog.Error(closeErr)
			}
		}
	}()
	req.Header.Add("Content-Type", "application/json")
	if err = webuiSelf.RequestBindToken(req, ctx); err != nil {
		logger.ProcLog.Errorf("RequestBindToken err: %+v", err)
		return
	}

	resp, err1 := httpsClient.Do(req)
	if err1 != nil {
		logger.ProcLog.Errorf("Send Charging Notification err: %+v", err1)
		return
	}
	if resp != nil && resp.Body != nil {
		if closeErr := resp.Body.Close(); closeErr != nil {
			logger.ProcLog.Error(closeErr)
		}
	}
}

// dbOperation writes or deletes subscribers through the DB layer. The DB
// layer carries on after a failed write and returns the failures joined; they
// are logged one per line and the handlers keep answering as before (errors
// were only logged here too).
func dbOperation(
	ctx context.Context,
	ueId string,
	servingPlmnId string,
	method string,
	subsData *SubsData,
	subsDatas []*SubsListIE,
	claims jwt.MapClaims,
	multiple bool,
) {
	key := db.SubscriberKey{UeId: ueId, ServingPlmnId: servingPlmnId}

	switch method {
	case "delete":
		if multiple {
			keys := make([]db.SubscriberKey, 0, len(subsDatas))
			for _, s := range subsDatas {
				keys = append(keys, db.SubscriberKey{UeId: s.UeId, ServingPlmnId: s.PlmnID})
			}
			logDbErrors("DeleteMultipleSubscribers", dbOp().DeleteSubscribers(ctx, keys, tenantScope(claims)))
		} else {
			logDbErrors("DeleteSubscriberByID", dbOp().DeleteSubscriber(ctx, key, tenantScope(claims)))
		}
	case "post", "put":
		sub := toSubscriberWrite(key, subsData, claims)
		var (
			events []db.RechargeEvent
			err    error
		)
		if method == "put" {
			events, err = dbOp().ReplaceSubscriber(ctx, sub)
			logDbErrors("PutSubscriberByID", err)
		} else {
			events, err = dbOp().CreateSubscriber(ctx, sub)
			logDbErrors("PostSubscriberByID", err)
		}
		// Before the abstraction the notification was sent in the middle of
		// the writes, before the new quota was stored; now it is sent after,
		// and only for charging records that were stored.
		for _, ev := range events {
			sendRechargeNotification(ev.UeId, ev.RatingGroup)
		}
	}
}

// toSubscriberWrite converts the API body into the records the DB layer stores.
func toSubscriberWrite(key db.SubscriberKey, subsData *SubsData, claims jwt.MapClaims) *db.SubscriberWrite {
	authSubs, errModel := WebAuthSubToModels(subsData.WebAuthenticationSubscription)
	if errModel != nil {
		logger.ProcLog.Errorf("WebAuthSubToModels err: %+v", errModel)
	}
	tenantId, _ := getClaimString(claims, "tenantId")

	for key, SnssaiData := range subsData.SmPolicyData.SmPolicySnssaiData {
		tmpSmPolicyDnnData := make(map[string]models.Udr_DR_SmPolicyDnnData)
		for dnnKey, dnn := range SnssaiData.SmPolicyDnnData {
			escapedDnn := EscapeDnn(dnnKey)
			tmpSmPolicyDnnData[escapedDnn] = dnn
		}
		SnssaiData.SmPolicyDnnData = tmpSmPolicyDnnData
		subsData.SmPolicyData.SmPolicySnssaiData[key] = SnssaiData
	}

	sub := &db.SubscriberWrite{
		SubscriberKey:                 key,
		TenantId:                      tenantId,
		WebAuthenticationSubscription: toBsonM(subsData.WebAuthenticationSubscription),
		AuthenticationSubscription:    toBsonM(authSubs),
		AmData:                        toBsonM(subsData.AccessAndMobilitySubscriptionData),
		SmfSelectionData:              toBsonM(subsData.SmfSelectionSubscriptionData),
		AmPolicyData:                  toBsonM(subsData.AmPolicyData),
		SmPolicyData:                  toBsonM(subsData.SmPolicyData),
	}
	for _, data := range subsData.SessionManagementSubscriptionData {
		sub.SmData = append(sub.SmData, db.SmDataEntry{SingleNssai: data.SingleNssai, Doc: toBsonM(data)})
	}
	for _, flowRule := range subsData.FlowRules {
		sub.FlowRules = append(sub.FlowRules, toBsonM(flowRule))
	}
	for _, qosFlow := range subsData.QosFlows {
		sub.QosFlows = append(sub.QosFlows, toBsonM(qosFlow))
	}
	for _, chargingData := range subsData.ChargingDatas {
		doc := toBsonM(chargingData)
		// Clear quota for offline charging flow
		if chargingData.ChargingMethod == ChargingOffline {
			doc["quota"] = "0"
		}
		sub.ChargingData = append(sub.ChargingData, db.ChargingDataEntry{
			Doc:    doc,
			Snssai: chargingData.Snssai,
			Dnn:    chargingData.Dnn,
			Filter: chargingData.Filter,
			QosRef: chargingData.QosRef,
			Quota:  chargingData.Quota,
		})
	}
	return sub
}

// Put subscriber by IMSI(ueId) and PlmnID(servingPlmnId)
func PutSubscriberByID(c *gin.Context) {
	setCorsHeader(c)
	logger.ProcLog.Infoln("Put One Subscriber Data")

	claims, err := getAuthenticatedClaims(c)
	if err != nil {
		logger.ProcLog.Errorln(err.Error())
		c.JSON(http.StatusUnauthorized, gin.H{
			"cause": "Illegal Token (Relogin required)!",
		})
		return
	}

	var subsData SubsData
	if bindErr := c.ShouldBindJSON(&subsData); bindErr != nil {
		logger.ProcLog.Errorf("PutSubscriberByID err: %v", bindErr)
		c.JSON(http.StatusBadRequest, gin.H{
			"cause": "JSON format incorrect",
		})
		return
	}
	ueId := c.Param("ueId")
	servingPlmnId := c.Param("servingPlmnId")
	amData, exists, ok := authorizeSubscriberIfExists(c, ueId, servingPlmnId)
	if !ok {
		return
	}
	writeClaims := claims
	if exists {
		tenantId, _ := subscriberTenantID(amData)
		writeClaims = claimsWithTenant(claims, tenantId)
	}

	if !validateSubscriberStaticIPsForWrite(c, &subsData, getDnnStaticIpPools) {
		return
	}
	if !validateSubscriberSMPolicyForWrite(c, &subsData) {
		return
	}

	// modify a gpsi-supi map
	gpsi := getMsisdn(toBsonM(subsData.AccessAndMobilitySubscriptionData)["gpsis"])
	if !validate(c.Request.Context(), ueId, gpsi) {
		logger.ProcLog.Errorf("duplicate gpsi: %v", gpsi)
		c.JSON(http.StatusBadRequest, gin.H{
			"cause": "duplicate gpsi",
		})
		return
	}

	logger.ProcLog.Infof("PutSubscriberByID gpsi: %+v", gpsi)
	identityDataOperation(c.Request.Context(), ueId, gpsi, "put")

	dbOperation(c.Request.Context(), ueId, servingPlmnId, "put", &subsData, nil, writeClaims, false)
	c.Status(http.StatusNoContent)
}

// Patch subscriber by IMSI(ueId) and PlmnID(servingPlmnId)
func PatchSubscriberByID(c *gin.Context) {
	setCorsHeader(c)
	logger.ProcLog.Infoln("Patch One Subscriber Data")

	if _, err := getAuthenticatedClaims(c); err != nil {
		logger.ProcLog.Errorln(err.Error())
		c.JSON(http.StatusUnauthorized, gin.H{
			"cause": "Illegal Token (Relogin required)!",
		})
		return
	}

	var subsData SubsData
	if err := c.ShouldBindJSON(&subsData); err != nil {
		logger.ProcLog.Errorf("PatchSubscriberByID err: %v", err)
		c.JSON(http.StatusBadRequest, gin.H{
			"cause": "JSON format incorrect",
		})
		return
	}

	ueId := c.Param("ueId")
	supi := gpsiToSupi(c.Request.Context(), ueId)
	servingPlmnId := c.Param("servingPlmnId")
	// checking whether gpsi is successfully transformed to supi or not
	if supi == "" {
		logger.ProcLog.Errorf("PatchSubscriberByID err: gpsi does not exists")
		c.JSON(http.StatusNotFound, gin.H{
			"cause": "gpsi does not exists",
		})
		return
	}
	amData, ok := requireSubscriberAccess(c, supi, servingPlmnId)
	if !ok {
		return
	}
	if !validateSubscriberStaticIPsForWrite(c, &subsData, getDnnStaticIpPools) {
		return
	}
	if !validateSubscriberSMPolicyForWrite(c, &subsData) {
		return
	}
	smPolicyDataBsonM := toBsonM(subsData.SmPolicyData)
	// With S-NSSAI entries the whole merged policy is written back (PutOne)
	// to drop old key aliases; otherwise it is merge-patched like the rest.
	replaceSmPolicy := subsData.SmPolicyData.SmPolicySnssaiData != nil
	if replaceSmPolicy {
		stored, err := orNil(dbOp().GetSmPolicyData(c.Request.Context(), supi))
		if err != nil {
			logger.ProcLog.Errorf("Read SM policy before patch: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{})
			return
		}
		patch, err := smPolicyUpdate(stored, subsData.SmPolicyData)
		if err != nil {
			logger.ProcLog.Errorf("Normalize stored SM policy: %v", err)
			c.JSON(http.StatusConflict, gin.H{"cause": "Stored SM policy requires repair"})
			return
		}
		smPolicyDataBsonM = patch
	}

	tenantId, _ := subscriberTenantID(amData)

	authSubs, errModels := WebAuthSubToModels(subsData.WebAuthenticationSubscription)
	if errModels != nil {
		logger.ProcLog.Errorf("WebAuthSubToModels err: %+v", errModels)
	}

	patch := &db.SubscriberPatch{
		SubscriberKey:                 db.SubscriberKey{UeId: supi, ServingPlmnId: servingPlmnId},
		TenantId:                      tenantId,
		WebAuthenticationSubscription: toBsonM(subsData.WebAuthenticationSubscription),
		AuthenticationSubscription:    toBsonM(authSubs),
		AmData:                        toBsonM(subsData.AccessAndMobilitySubscriptionData),
		SmData:                        make([]db.Document, 0, len(subsData.SessionManagementSubscriptionData)),
		SmfSelectionData:              toBsonM(subsData.SmfSelectionSubscriptionData),
		AmPolicyData:                  toBsonM(subsData.AmPolicyData),
		SmPolicyData:                  smPolicyDataBsonM,
		ReplaceSmPolicyData:           replaceSmPolicy,
	}
	for _, data := range subsData.SessionManagementSubscriptionData {
		patch.SmData = append(patch.SmData, toBsonM(data))
	}

	if err := dbOp().PatchSubscriber(c.Request.Context(), patch); err != nil {
		logger.ProcLog.Errorf("PatchSubscriberByID err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}

	c.Status(http.StatusNoContent)
}

func removeCdrFile(cdrFilePath string) {
	files, err := filepath.Glob(cdrFilePath + "*.cdr")
	if err != nil {
		logger.BillingLog.Warnf("CDR file not found in %s", cdrFilePath)
	}

	for _, file := range files {
		if _, err = os.Stat(file); err == nil {
			logger.BillingLog.Infof("Remove CDR file: %s", file)
			if err = os.Remove(file); err != nil {
				logger.BillingLog.Warnf("Failed to remove CDR file: %s\n", file)
			}
		}
	}
}

// Delete subscriber by IMSI(ueId) and PlmnID(servingPlmnId)
func DeleteSubscriberByID(c *gin.Context) {
	setCorsHeader(c)
	logger.ProcLog.Infoln("Delete One Subscriber Data")

	claims, err := getAuthenticatedClaims(c)
	if err != nil {
		logger.ProcLog.Errorln(err.Error())
		c.JSON(http.StatusUnauthorized, gin.H{
			"cause": "Illegal Token (Relogin required)!",
		})
		return
	}

	ueId := c.Param("ueId")
	supi := gpsiToSupi(c.Request.Context(), ueId)
	servingPlmnId := c.Param("servingPlmnId")
	// checking whether supi is successfully transformed to supi or not
	if supi == "" {
		logger.ProcLog.Errorf("DeleteSubscriberByID err: supi does not exists")
		c.JSON(http.StatusNotFound, gin.H{
			"cause": "supi does not exists",
		})
		return
	}

	if _, ok := requireSubscriberAccess(c, supi, servingPlmnId); !ok {
		return
	}

	dbOperation(c.Request.Context(), supi, servingPlmnId, "delete", nil, nil, claims, false)

	CdrFilePath := "/tmp/webconsole/"
	removeCdrFile(CdrFilePath)

	c.Status(http.StatusNoContent)
}

// Delete multiple subscribers
func DeleteMultipleSubscribers(c *gin.Context) {
	setCorsHeader(c)
	logger.ProcLog.Infoln("Delete Multiple Subscribers")

	claims, err := getAuthenticatedClaims(c)
	if err != nil {
		logger.ProcLog.Errorln(err.Error())
		c.JSON(http.StatusUnauthorized, gin.H{
			"cause": "Illegal Token (Relogin required)!",
		})
		return
	}

	var subsDatas []*SubsListIE
	if bindErr := c.ShouldBindJSON(&subsDatas); bindErr != nil {
		logger.ProcLog.Errorf("DeleteMultipleSubscribers err: %+v", bindErr)
		c.JSON(http.StatusBadRequest, gin.H{
			"cause": "JSON format incorrect",
		})
		return
	}
	if len(subsDatas) == 0 {
		c.Status(http.StatusNoContent)
		return
	}

	for _, subsData := range subsDatas {
		if subsData == nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"cause": "JSON format incorrect",
			})
			return
		}
		if _, ok := requireSubscriberAccess(c, subsData.UeId, subsData.PlmnID); !ok {
			return
		}
	}

	dbOperation(c.Request.Context(), "", "", "delete", nil, subsDatas, claims, true)

	c.Status(http.StatusNoContent)
}

func GetRegisteredUEContext(c *gin.Context) {
	setCorsHeader(c)

	logger.ProcLog.Infoln("Get Registered UE Context")

	webuiSelf := webui_context.GetSelf()
	webuiSelf.UpdateNfProfiles()

	isAdmin := CheckAuth(c)

	supi, supiExists := c.Params.Get("supi")
	// TODO: support fetching data from multiple AMFs
	if amfUris := webuiSelf.GetOamUris(models.Nrf_NFMgmt_NFType_AMF); amfUris != nil {
		var requestUri string

		if supiExists {
			requestUri = fmt.Sprintf("%s/namf-oam/v1/registered-ue-context/%s", amfUris[0], supi)
		} else {
			requestUri = fmt.Sprintf("%s/namf-oam/v1/registered-ue-context", amfUris[0])
		}

		ctx, pd, tokerErr := webui_context.GetSelf().GetTokenCtx(
			models.Nrf_NFMgmt_ServiceName_NAMF_OAM, models.Nrf_NFMgmt_NFType_AMF)
		if tokerErr != nil {
			logger.ProcLog.Errorf("GetTokenCtx error: %+v", tokerErr)
			c.JSON(http.StatusInternalServerError, pd)
			return
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestUri, nil)
		if err != nil {
			logger.ProcLog.Error(err)
			c.JSON(http.StatusInternalServerError, gin.H{})
			return
		}

		if err = webui_context.GetSelf().RequestBindToken(req, ctx); err != nil {
			logger.ProcLog.Error(err)
			c.JSON(http.StatusInternalServerError, gin.H{})
			return
		}

		resp, err := httpsClient.Do(req)
		if err != nil {
			logger.ProcLog.Error(err)
			c.JSON(http.StatusInternalServerError, gin.H{})
			return
		}
		defer func() {
			if closeErr := resp.Body.Close(); closeErr != nil {
				logger.ProcLog.Error(closeErr)
			}
		}()

		// Filter by tenant.
		tenantId, err := GetTenantId(c)
		if err != nil {
			logger.ProcLog.Errorln(err.Error())
			c.JSON(http.StatusUnauthorized, gin.H{
				"cause": "Illegal or Nil token",
			})
			return
		}

		if isAdmin {
			sendResponseToClient(c, resp)
		} else {
			sendResponseToClientFilterTenant(c, resp, tenantId)
		}
	} else {
		logger.ProcLog.Warningln("No AMF found!")
		c.JSON(http.StatusNotFound, gin.H{
			"cause": "No AMF Found",
		})
	}
}

func GetUEPDUSessionInfo(c *gin.Context) {
	setCorsHeader(c)

	logger.ProcLog.Infoln("Get UE PDU Session Info")

	webuiSelf := webui_context.GetSelf()
	webuiSelf.UpdateNfProfiles()

	smContextRef, smContextRefExists := c.Params.Get("smContextRef")
	if !smContextRefExists {
		c.JSON(http.StatusBadRequest, gin.H{})
		return
	}

	isAdmin := CheckAuth(c)
	tenantId, err := GetTenantId(c)
	if err != nil {
		logger.ProcLog.Errorln(err.Error())
		c.JSON(http.StatusUnauthorized, gin.H{
			"cause": "Illegal or Nil token",
		})
		return
	}

	// TODO: support fetching data from multiple SMF
	if smfUris := webuiSelf.GetOamUris(models.Nrf_NFMgmt_NFType_SMF); smfUris != nil {
		requestUri := fmt.Sprintf("%s/nsmf-oam/v1/ue-pdu-session-info/%s", smfUris[0], smContextRef)

		ctx, pd, tokerErr := webui_context.GetSelf().GetTokenCtx(
			models.Nrf_NFMgmt_ServiceName_NSMF_OAM, models.Nrf_NFMgmt_NFType_SMF)
		if tokerErr != nil {
			logger.ProcLog.Errorf("GetTokenCtx error: %+v", tokerErr)
			c.JSON(http.StatusInternalServerError, pd)
			return
		}

		var req *http.Request
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, requestUri, nil)
		if err != nil {
			logger.ProcLog.Error(err)
			c.JSON(http.StatusInternalServerError, gin.H{})
			return
		}
		if err = webui_context.GetSelf().RequestBindToken(req, ctx); err != nil {
			logger.ProcLog.Error(err)
			c.JSON(http.StatusInternalServerError, gin.H{})
			return
		}

		var resp *http.Response
		resp, err = httpsClient.Do(req)
		if err != nil {
			logger.ProcLog.Error(err)
			c.JSON(http.StatusInternalServerError, gin.H{})
			return
		}
		defer func() {
			if closeErr := resp.Body.Close(); closeErr != nil {
				logger.ProcLog.Error(closeErr)
			}
		}()

		if isAdmin {
			sendResponseToClient(c, resp)
		} else {
			sendResponseToClientFilterTenantSingle(c, resp, tenantId)
		}
	} else {
		c.JSON(http.StatusInternalServerError, gin.H{
			"cause": "No SMF Found",
		})
	}
}

// sendResponseToClientFilterTenantSingle forwards a single-object OAM response
// (e.g. SMF ue-pdu-session-info) only when its Supi belongs to the caller's
// tenant, so a non-admin user cannot read another tenant's PDU session.
func sendResponseToClientFilterTenantSingle(c *gin.Context, response *http.Response, tenantId string) {
	// Preserve upstream error responses as-is; only apply tenant check on success.
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		sendResponseToClient(c, response)
		return
	}

	var jsonData map[string]interface{}
	if err := json.NewDecoder(response.Body).Decode(&jsonData); err != nil {
		logger.ProcLog.Errorf("sendResponseToClientFilterTenantSingle err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}

	supi, ok := jsonData["Supi"].(string)
	if !ok || supi == "" {
		c.JSON(http.StatusForbidden, gin.H{
			"cause": "Subscriber does not belong to this tenant",
		})
		return
	}

	// Point query instead of loading all tenant rows (avoids O(N) scan).
	amData, err := orNil(dbOp().GetAmDataByTenant(c.Request.Context(), tenantId, supi))
	if err != nil {
		logger.ProcLog.Errorf("sendResponseToClientFilterTenantSingle err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{})
		return
	}
	if len(amData) == 0 {
		c.JSON(http.StatusForbidden, gin.H{
			"cause": "Subscriber does not belong to this tenant",
		})
		return
	}

	c.JSON(response.StatusCode, jsonData)
}

func ChangePasswordInfo(c *gin.Context) {
	setCorsHeader(c)

	// Need to get tenantId.
	tenantId, err := GetTenantId(c)
	if err != nil {
		logger.ProcLog.Errorln(err.Error())
		c.JSON(http.StatusUnauthorized, gin.H{
			"cause": "Illegal or Nil token",
		})
		return
	}

	var newUserData User
	if err = c.ShouldBindJSON(&newUserData); err != nil {
		logger.ProcLog.Errorln(err.Error())
		c.JSON(http.StatusBadRequest, gin.H{})
		return
	}

	claims, err := getAuthenticatedClaims(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{})
		return
	}

	userId, ok := getClaimString(claims, "sub")
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{})
		return
	}

	userDataInterface, err := orNil(dbOp().GetUser(c.Request.Context(), tenantId, userId))
	if err != nil {
		logger.ProcLog.Errorf("ChangePassword err: %+v", err)
	}
	if len(userDataInterface) == 0 {
		c.JSON(http.StatusNotFound, gin.H{})
		return
	}

	var userData User
	err = json.Unmarshal(mapToByte(userDataInterface), &userData)
	if err != nil {
		logger.ProcLog.Errorf("JSON Unmarshal err: %+v", err)
	}

	if newUserData.EncryptedPassword != "" {
		hash, err_gen := bcrypt.GenerateFromPassword([]byte(newUserData.EncryptedPassword), DefaultBcryptCost)
		if err_gen != nil {
			logger.ProcLog.Errorf("GenerateFromPassword err: %+v", err_gen)
		}
		userData.EncryptedPassword = string(hash)
	}

	userBsonM := toBsonM(userData)
	if err_put := dbOp().PutUser(c.Request.Context(), tenantId, userId, userBsonM); err_put != nil {
		logger.ProcLog.Errorf("PutUserByID err: %+v", err_put)
	}

	c.JSON(http.StatusOK, userData)
}

func OptionsSubscribers(c *gin.Context) {
	setCorsHeader(c)

	c.Status(http.StatusNoContent)
}

// Delete profile by profileName
func DeleteProfile(c *gin.Context) {
	setCorsHeader(c)
	logger.ProcLog.Infoln("Delete One Profile Data")

	profileName := c.Param("profileName")
	pf, err := orNil(dbOp().GetProfile(c.Request.Context(), profileName))
	if err != nil {
		logger.ProcLog.Errorf("DeleteProfile err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"cause": err.Error()})
		return
	}
	if len(pf) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"cause": profileName + " does not exist"})
		return
	}

	if err = dbProfileOperation(c.Request.Context(), profileName, "delete", nil, nil, false); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"cause": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": profileName + " has already been deleted"})
}

// Delete multiple profiles
func DeleteMultipleProfiles(c *gin.Context) {
	setCorsHeader(c)
	logger.ProcLog.Infoln("Delete Multiple Profiles")
	var profileDatas []*Profile
	if err := c.ShouldBindJSON(&profileDatas); err != nil {
		logger.ProcLog.Errorf("DeleteMultipleProfiles err: %+v", err)
		c.JSON(http.StatusBadRequest, gin.H{
			"cause": "JSON format incorrect",
		})
		return
	}

	if err := dbProfileOperation(c.Request.Context(), "", "delete", nil, profileDatas, true); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"cause": err.Error()})
		return
	}

	c.Status(http.StatusNoContent)
}

// Get profile list
func GetProfiles(c *gin.Context) {
	setCorsHeader(c)
	logger.ProcLog.Infoln("Get All Profiles List")

	pfs := make([]string, 0)
	profileList, err := dbOp().ListProfiles(c.Request.Context())
	if err != nil {
		logger.ProcLog.Errorf("GetProfiles err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"cause": err.Error()})
		return
	}
	for _, profile := range profileList {
		profileName := profile["profileName"]

		pfs = append(pfs, profileName.(string))
	}
	c.JSON(http.StatusOK, pfs)
}

// Get profile by profileName
func GetProfile(c *gin.Context) {
	setCorsHeader(c)
	logger.ProcLog.Infoln("Get One Profile Data")

	profileName := c.Param("profileName")

	profile, err := orNil(dbOp().GetProfile(c.Request.Context(), profileName))
	if err != nil {
		logger.ProcLog.Errorf("GetProfile err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"cause": err.Error()})
		return
	}
	var pf Profile
	err = json.Unmarshal(mapToByte(profile), &pf)
	if err != nil {
		logger.ProcLog.Errorf("JSON Unmarshal err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"cause": err.Error()})
		return
	}
	c.JSON(http.StatusOK, pf)
}

// Post profile
func PostProfile(c *gin.Context) {
	setCorsHeader(c)
	logger.ProcLog.Infoln("Post One Profile Data")

	var profile Profile
	if err := c.ShouldBindJSON(&profile); err != nil {
		logger.ProcLog.Errorf("PostProfile err: %+v", err)
		c.JSON(http.StatusBadRequest, gin.H{"cause": "JSON format incorrect"})
		return
	}

	tenantData, err := orNil(dbOp().GetTenantByName(c.Request.Context(), "admin"))
	if err != nil {
		logger.ProcLog.Errorf("GetProfile err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"cause": err.Error()})
		return
	}
	profile.TenantId = tenantData["tenantId"].(string)

	pf, err := orNil(dbOp().GetProfile(c.Request.Context(), profile.ProfileName))
	if err != nil {
		logger.ProcLog.Errorf("GetProfile err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"cause": err.Error()})
		return
	}
	if len(pf) != 0 {
		c.JSON(http.StatusConflict, gin.H{"cause": profile.ProfileName + " already exists"})
		return
	}

	logger.ProcLog.Infof("PostProfile: %+v", profile.ProfileName)
	if err = dbProfileOperation(c.Request.Context(), profile.ProfileName, "post", &profile, nil, false); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"cause": err.Error()})
		return
	}
	c.JSON(http.StatusOK, profile)
}

// Put profile by profileName
func PutProfile(c *gin.Context) {
	setCorsHeader(c)
	logger.ProcLog.Infoln("Put One Profile Data")

	profileName := c.Param("profileName")

	var profile Profile
	if err := c.ShouldBindJSON(&profile); err != nil {
		logger.ProcLog.Errorf("PutProfile err: %+v", err)
		c.JSON(http.StatusBadRequest, gin.H{"cause": "JSON format incorrect"})
		return
	}

	pf, err := orNil(dbOp().GetProfile(c.Request.Context(), profile.ProfileName))
	if err != nil {
		logger.ProcLog.Errorf("PutProfile err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"cause": err.Error()})
		return
	}
	if len(pf) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"cause": profileName + " does not exist"})
		return
	}

	tenantData, err := orNil(dbOp().GetTenantByName(c.Request.Context(), "admin"))
	if err != nil {
		logger.ProcLog.Errorf("GetProfile err: %+v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"cause": err.Error()})
		return
	}
	profile.TenantId = tenantData["tenantId"].(string)

	logger.ProcLog.Infof("PutProfile: %+v", profile.ProfileName)
	if err = dbProfileOperation(c.Request.Context(), profileName, "put", &profile, nil, false); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"cause": err.Error()})
		return
	}
	c.JSON(http.StatusOK, profile)
}

func dbProfileOperation(
	ctx context.Context,
	profileName string,
	method string,
	profile *Profile,
	profileDatas []*Profile,
	multiple bool,
) (err error) {
	switch method {
	case "put":
		if err = dbOp().ReplaceProfile(ctx, profileName, toBsonM(profile)); err != nil {
			logger.ProcLog.Errorf("PutProfile err: %+v", err)
		}
	case "post":
		if err = dbOp().PutProfile(ctx, profileName, toBsonM(profile)); err != nil {
			logger.ProcLog.Errorf("PostProfile err: %+v", err)
		}
	case "delete":
		if multiple {
			names := make([]string, 0, len(profileDatas))
			for _, profileData := range profileDatas {
				names = append(names, profileData.ProfileName)
			}
			if err = dbOp().DeleteProfiles(ctx, names); err != nil {
				logger.ProcLog.Errorf("DeleteMultipleProfiles err: %+v", err)
			}
		} else {
			if err = dbOp().DeleteProfile(ctx, profileName); err != nil {
				logger.ProcLog.Errorf("DeleteProfile err: %+v", err)
			}
		}
	}
	return err
}
