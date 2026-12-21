package mat33

import (
	"testing"

	"github.com/ahmedtd/gogames/lib/vmath/vec3"
	"github.com/google/go-cmp/cmp"
)

func TestMulMM(t *testing.T) {
	testCases := []struct {
		desc string
		a    T
		b    T
		want T
	}{
		{
			desc: "identity",
			a:    Identity(),
			b:    Identity(),
			want: Identity(),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.desc, func(t *testing.T) {
			got := MulMM(tc.a, tc.b)
			if diff := cmp.Diff(got, tc.want); diff != "" {
				t.Fatalf("Bad; diff (-got +want):\n%s", diff)
			}
		})
	}
}

func TestSkew(t *testing.T) {
	v, u := vec3.T{1, 2, 3}, vec3.T{-2, 0.5, 4}
	if got, want := MulMV(Skew(v), u), vec3.CProd(v, u); got != want {
		t.Errorf("Skew(v) u = %v, want %v", got, want)
	}
}
