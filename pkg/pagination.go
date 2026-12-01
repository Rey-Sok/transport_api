package pkg

type PageQuery struct {
	Page    int `form:"page,default=1" binding:"min=1"`
	PerPage int `form:"per_page,default=10" binding:"min=1"`
}

func (q PageQuery) Limit() int {
	return min(q.PerPage, 100)
}

func (q PageQuery) Offset() int {
	return (q.Page - 1) * q.Limit()
}

func NewMeta(q PageQuery, total int64) Meta {
	limit := q.Limit()
	totalPages := 0

	if total > 0 {
		totalPages = int(total / int64(limit))
		if total%int64(limit) != 0 {
			totalPages++
		}
	}

	return Meta{
		Page:       q.Page,
		PerPage:    limit,
		Total:      int(total),
		TotalPages: totalPages,
	}
}
