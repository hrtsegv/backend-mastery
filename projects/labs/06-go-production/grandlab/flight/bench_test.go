package flight

import (
	"context"
	"testing"
)

// BenchmarkDo measures the healthy path, one caller and no merging: what the fix
// costs every request that needed no fixing.
func BenchmarkDo(b *testing.B) {
	for name, g := range map[string]Group{
		"flawed": NewFlawed(),
		"fixed":  NewFixed(64, timeout),
	} {
		b.Run(name, func(b *testing.B) {
			ctx := context.Background()
			b.ReportAllocs()
			for b.Loop() {
				if _, err := g.Do(ctx, "k", ok); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
