package handler

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// queryOptionalFloat 解析可选的浮点 query 参数；空值返回 nil，非法数字返回错误。
func queryOptionalFloat(q url.Values, key string) (*float64, error) {
	raw := strings.TrimSpace(q.Get(key))
	if raw == "" {
		return nil, nil
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return nil, fmt.Errorf("%s must be a number", key)
	}
	return &v, nil
}

// queryOptionalInt 解析可选的整型 query 参数；空值返回 nil，非法数字返回错误。
func queryOptionalInt(q url.Values, key string) (*int, error) {
	raw := strings.TrimSpace(q.Get(key))
	if raw == "" {
		return nil, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return nil, fmt.Errorf("%s must be an integer", key)
	}
	return &v, nil
}
