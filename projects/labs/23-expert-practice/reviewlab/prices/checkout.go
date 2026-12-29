package prices

import "context"

// Total is NOT part of the pull request. It has been here for a year, and Get returned a Price then,
// not a *Price.
func Total(ctx context.Context, c *Cache, skus []string, discountPercent int64) (int64, error) {
	var sum int64
	for _, sku := range skus {
		p, err := c.Get(ctx, sku)
		if err != nil {
			return 0, err
		}
		p.Cents -= p.Cents * discountPercent / 100
		sum += p.Cents
	}
	return sum, nil
}
