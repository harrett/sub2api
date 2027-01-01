package admin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAdminUserList_VIPStatus(t *testing.T) {
	stub := &listUsersFilterStub{}
	r := gin.New()
	r.GET("/admin/users", NewUserHandler(stub, nil, nil, nil, nil, nil, nil).List)
	for _, status := range []string{"pending", "enabled", "none", ""} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/users?role=user&vip_status="+status, nil))
		require.Equal(t, http.StatusOK, w.Code)
		require.Equal(t, status, stub.captured.VIPStatus)
		require.Equal(t, "user", stub.captured.Role)
	}

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/users?vip_status=unknown", nil))
	require.Equal(t, http.StatusBadRequest, w.Code)

	req := httptest.NewRequest(http.MethodGet, "/admin/users?vip_status=pending", nil)
	req = req.WithContext(adminaccess.WithPrincipal(req.Context(), &adminaccess.Principal{
		KeyID: "limited", Policy: adminaccess.Policy{GlobalPermissions: []string{"users.read"}},
	}))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusForbidden, w.Code)
}
