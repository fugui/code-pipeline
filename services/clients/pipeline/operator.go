package pipeline

import (
	"context"
	"strings"

	commonAuth "code-common/backend/auth"
	"code-pipeline/utils"
)

// ResolveOperatorIdentifier 解析当前操作者的工号/身份标识：
// 1. 优先从 Context ("employeeID" 或 auth.ContextEmployeeID) 获取
// 2. 若 Context 中工号为空，尝试通过 Context 中的 UserID / Email / Username 从 Store 查询
// 3. 若用户记录中无 EmployeeID，则回退为 Username 或 Email 前缀
// 4. 对工号进行 FormatEmployeeID 格式化
// 5. 若上述全为空，最后回退为 "system"
func (c *HTTPClient) ResolveOperatorIdentifier(ctx context.Context) string {
	if ctx == nil {
		return "system"
	}

	var rawEmpID string
	// 1. 尝试从 Context 读取工号
	if v, ok := ctx.Value("employeeID").(string); ok && strings.TrimSpace(v) != "" {
		rawEmpID = strings.TrimSpace(v)
	} else if v, ok := ctx.Value(commonAuth.ContextEmployeeID).(string); ok && strings.TrimSpace(v) != "" {
		rawEmpID = strings.TrimSpace(v)
	}

	// 2. 若 Context 中工号为空，尝试通过 Store 回源查询
	if rawEmpID == "" && c.store != nil {
		var uid uint
		if idVal, ok := ctx.Value("userID").(uint); ok && idVal > 0 {
			uid = idVal
		} else if idVal, ok := ctx.Value(commonAuth.ContextUserID).(uint); ok && idVal > 0 {
			uid = idVal
		}

		var email string
		if eVal, ok := ctx.Value("email").(string); ok && strings.TrimSpace(eVal) != "" {
			email = strings.TrimSpace(eVal)
		} else if eVal, ok := ctx.Value(commonAuth.ContextEmail).(string); ok && strings.TrimSpace(eVal) != "" {
			email = strings.TrimSpace(eVal)
		}

		var username string
		if uVal, ok := ctx.Value("username").(string); ok && strings.TrimSpace(uVal) != "" {
			username = strings.TrimSpace(uVal)
		} else if uVal, ok := ctx.Value(commonAuth.ContextUsername).(string); ok && strings.TrimSpace(uVal) != "" {
			username = strings.TrimSpace(uVal)
		}

		if uid > 0 || email != "" || username != "" {
			if user, err := c.store.FindUserForOperator(uid, email, username); err == nil && user != nil {
				if strings.TrimSpace(user.EmployeeID) != "" {
					rawEmpID = strings.TrimSpace(user.EmployeeID)
				} else if strings.TrimSpace(user.Username) != "" {
					rawEmpID = strings.TrimSpace(user.Username)
				} else if strings.TrimSpace(user.Email) != "" {
					rawEmpID = strings.Split(strings.TrimSpace(user.Email), "@")[0]
				}
			}
		}
	}

	// 3. 若 Store 中仍未查到，尝试从 Context 携带的 email/username 兜底
	if rawEmpID == "" {
		if uVal, ok := ctx.Value("username").(string); ok && strings.TrimSpace(uVal) != "" {
			rawEmpID = strings.TrimSpace(uVal)
		} else if eVal, ok := ctx.Value("email").(string); ok && strings.TrimSpace(eVal) != "" {
			rawEmpID = strings.Split(strings.TrimSpace(eVal), "@")[0]
		}
	}

	// 4. 执行工号统一格式化
	formatted := utils.FormatEmployeeID(rawEmpID)
	if formatted == "" {
		return "system"
	}
	return formatted
}
