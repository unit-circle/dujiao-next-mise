package aftersalesbootstrap

import (
	"github.com/dujiao-next/internal/app/container"
	afterhttp "github.com/dujiao-next/internal/modules/aftersales/transport/http"
	"github.com/gin-gonic/gin"
)

func RegisterUser(g *gin.RouterGroup, c *container.Container) {
	afterhttp.New(Install(c)).RegisterUser(g)
}
func RegisterAdmin(g *gin.RouterGroup, c *container.Container) {
	afterhttp.New(Install(c)).RegisterAdmin(g)
}
