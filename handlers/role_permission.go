package handlers

import (
	"errors"
	"log"
	"net/http"
	"strconv"

	"transport_api/config"
	"transport_api/models"
	"transport_api/pkg"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type rolePermissionsRequest struct {
	PermissionIDs *[]int `json:"permission_ids"`
}

func rolePermissionID(c *gin.Context) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		pkg.Fail(c, http.StatusBadRequest, "INVALID_ROLE_ID", "Role ID must be a positive integer")
		return 0, false
	}
	return id, true
}

// Only staff roles are manageable through these endpoints.
func managedRole(db *gorm.DB, id int, lock bool) (models.Role, error) {
	var role models.Role
	query := db.Where("role_id = ? AND UPPER(role_name) IN ?", id, []string{"ADMIN", "STAFF", "DRIVER"})
	if lock {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	err := query.First(&role).Error
	return role, err
}

func rolePermissionError(c *gin.Context, err error) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		pkg.Fail(c, http.StatusNotFound, "ROLE_NOT_FOUND", "Role not found")
		return
	}
	log.Printf("role permissions: %v", err)
	pkg.Fail(c, http.StatusInternalServerError, "DATABASE_ERROR", "Role or permission operation failed")
}

// GetAllRoles returns the roles used by staff accounts.
// @Summary Get All Roles
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Roles and permissions
// @Produce json
// @Success 200 {object} pkg.Response{data=[]models.Role} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Router /api/v1/roles [get]
func GetAllRoles(c *gin.Context) {
	var roles []models.Role
	err := config.DB.WithContext(c.Request.Context()).
		Where("UPPER(role_name) IN ?", []string{"ADMIN", "STAFF", "DRIVER"}).
		Order("role_name ASC, role_id ASC").Find(&roles).Error
	if err != nil {
		rolePermissionError(c, err)
		return
	}
	if roles == nil {
		roles = []models.Role{}
	}
	pkg.OK(c, roles)
}

func rolePermissions(db *gorm.DB, roleID int) ([]models.Permission, error) {
	var permissions []models.Permission
	err := db.Table("permission").
		Select("permission.*").
		Joins("JOIN role_permission ON role_permission.permission_id = permission.permission_id").
		Where("role_permission.role_id = ?", roleID).
		Order("permission.module ASC, permission.action ASC, permission.permission_id ASC").
		Scan(&permissions).Error
	if permissions == nil {
		permissions = []models.Permission{}
	}
	return permissions, err
}

// GetRolePermissions reads the current assignments directly from PostgreSQL.
// @Summary Get Role Permissions
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Roles and permissions
// @Produce json
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=[]models.Permission} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/roles/{id}/permissions [get]
func GetRolePermissions(c *gin.Context) {
	id, ok := rolePermissionID(c)
	if !ok {
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	if _, err := managedRole(db, id, false); err != nil {
		rolePermissionError(c, err)
		return
	}
	permissions, err := rolePermissions(db, id)
	if err != nil {
		rolePermissionError(c, err)
		return
	}
	pkg.OK(c, permissions)
}

// UpdateRolePermissions replaces the complete set atomically, including an empty set.
// @Summary Update Role Permissions
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Roles and permissions
// @Produce json
// @Accept json
// @Param request body handlers.rolePermissionsRequest true "Request body"
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=[]models.Permission} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/roles/{id}/permissions [put]
func UpdateRolePermissions(c *gin.Context) {
	id, ok := rolePermissionID(c)
	if !ok {
		return
	}
	var req rolePermissionsRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.PermissionIDs == nil {
		pkg.Fail(c, http.StatusBadRequest, "INVALID_PERMISSIONS", "permission_ids must be an array")
		return
	}
	ids := *req.PermissionIDs
	seen := make(map[int]struct{}, len(ids))
	for _, permissionID := range ids {
		if permissionID <= 0 {
			pkg.Fail(c, http.StatusBadRequest, "INVALID_PERMISSIONS", "Permission IDs must be positive integers")
			return
		}
		if _, exists := seen[permissionID]; exists {
			pkg.Fail(c, http.StatusBadRequest, "INVALID_PERMISSIONS", "Permission IDs must be unique")
			return
		}
		seen[permissionID] = struct{}{}
	}

	db := config.DB.WithContext(c.Request.Context())
	var permissions []models.Permission
	errInvalidIDs := errors.New("unknown permission IDs")
	err := db.Transaction(func(tx *gorm.DB) error {
		// Lock the role so simultaneous replacements cannot interleave.
		if _, err := managedRole(tx, id, true); err != nil {
			return err
		}
		if len(ids) > 0 {
			var count int64
			if err := tx.Model(&models.Permission{}).Where("permission_id IN ?", ids).Count(&count).Error; err != nil {
				return err
			}
			if count != int64(len(ids)) {
				return errInvalidIDs
			}
		}
		if err := tx.Where("role_id = ?", id).Delete(&models.RolePermission{}).Error; err != nil {
			return err
		}
		if len(ids) > 0 {
			assignments := make([]models.RolePermission, 0, len(ids))
			for _, permissionID := range ids {
				assignments = append(assignments, models.RolePermission{RoleID: id, PermissionID: permissionID})
			}
			if err := tx.CreateInBatches(assignments, 500).Error; err != nil {
				return err
			}
		}
		var err error
		permissions, err = rolePermissions(tx, id)
		return err
	})
	if errors.Is(err, errInvalidIDs) {
		pkg.Fail(c, http.StatusBadRequest, "INVALID_PERMISSIONS", "One or more permissions do not exist")
		return
	}
	if err != nil {
		rolePermissionError(c, err)
		return
	}
	pkg.OK(c, permissions)
}

// GetAllPermissions groups the available permissions by their module.
// @Summary Get All Permissions
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Roles and permissions
// @Produce json
// @Success 200 {object} pkg.Response "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Router /api/v1/permissions [get]
func GetAllPermissions(c *gin.Context) {
	var permissions []models.Permission
	if err := config.DB.WithContext(c.Request.Context()).
		Order("module ASC, action ASC, permission_id ASC").Find(&permissions).Error; err != nil {
		rolePermissionError(c, err)
		return
	}
	grouped := make(map[string][]models.Permission)
	for _, permission := range permissions {
		grouped[permission.Module] = append(grouped[permission.Module], permission)
	}
	pkg.OK(c, grouped)
}
