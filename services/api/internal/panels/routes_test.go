package panels

import (
	"github.com/gin-gonic/gin"
	"github.com/jumpsre/ainm/services/api/testutil/contractroute"
	"testing"
)

func TestPanelContract(t *testing.T) {
	router := gin.New()
	guard := new(contractroute.Inspector)
	Register(router, guard, nil)
	contractroute.Check(t, router, guard, "panels")
}
