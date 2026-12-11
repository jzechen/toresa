/**
 * @Time: 2023/10/20 16:24
 * @Author: jzechen
 * @File: services.go
 * @Software: GoLand collector
 */

package services

import (
	"github.com/jzechen/toresa/pkg/manager/services/admin"
	"github.com/jzechen/toresa/pkg/manager/services/material"
	"github.com/jzechen/toresa/pkg/manager/services/sina"
)

type Interface interface {
	sina.Interface
	material.Interface
	admin.Interface
}
