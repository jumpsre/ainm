package reporting

import (
	"github.com/gin-gonic/gin"
	"github.com/jumpsre/ainm/services/api/testutil/contractroute"
	"testing"
)

func TestRoutesMatchContract(t *testing.T) {
	engine := gin.New()
	inspector := new(contractroute.Inspector)
	Register(engine, inspector)
	contractroute.Check(t, engine, inspector, "dashboard", "audit")
}
