package unifi

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var (
	springValidationCount = regexp.MustCompile(`^Validation failed for argument \[\d+\] in .* with (\d+) errors?: `)
	springFieldError      = regexp.MustCompile(`Field error in object '[^']*' on field '([^']+)': .*?default message \[([^\]]*)\]\]`)
)

// springValidationFields reduces a Spring "Validation failed" message to its
// field errors, sorted: "interfaces[0].cost (must not be null), ...". The
// raw message lists them in no fixed order, and names the controller method
// and DTO by their obfuscated names, which differ between builds of one
// release. ok is false for any other message, or one whose field errors do
// not account for the count it states, which is then kept as it is.
func springValidationFields(msg string) (string, bool) {
	m := springValidationCount.FindStringSubmatch(msg)
	if m == nil {
		return "", false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return "", false
	}
	errs := springFieldError.FindAllStringSubmatch(msg, -1)
	if len(errs) != n {
		return "", false
	}
	out := make([]string, 0, n)
	for _, e := range errs {
		out = append(out, fmt.Sprintf("%s (%s)", e[1], e[2]))
	}
	slices.Sort(out)
	return strings.Join(out, ", "), true
}

func TestSpringValidationFields(t *testing.T) {
	fieldErr := func(f string) string {
		return "[Field error in object 'TLBZlIPPxYdAQ' on field '" + f + "': rejected value [null]; " +
			"codes [NotNull.TLBZlIPPxYdAQ." + f + ",NotNull]; arguments " +
			"[org.springframework.context.support.DefaultMessageSourceResolvable: codes [x." + f + "]; " +
			"arguments []; default message [" + f + "]]; default message [must not be null]]"
	}
	head := "Validation failed for argument [1] in public com.ubnt.i.b.P.TLBZlIPPxYdAQ " +
		"com.ubnt.net.l.T.pLZcbZDS.TbFu(com.ubnt.data.uvRefXB,com.ubnt.i.b.P.TLBZlIPPxYdAQ) with 2 errors: "
	want := "interfaces[0].cost (must not be null), interfaces[0].priority (must not be null)"
	for _, order := range [][2]string{{"interfaces[0].cost", "interfaces[0].priority"}, {"interfaces[0].priority", "interfaces[0].cost"}} {
		got, ok := springValidationFields(head + fieldErr(order[0]) + " " + fieldErr(order[1]) + " ")
		if !ok || got != want {
			t.Errorf("%v first: got %q, %v; want %q", order[0], got, ok, want)
		}
	}
	if _, ok := springValidationFields(head + fieldErr("interfaces[0].cost")); ok {
		t.Error("a message with fewer field errors than it states must be kept as it is")
	}
	if _, ok := springValidationFields("api.err.InvalidPayload"); ok {
		t.Error("a message of another kind must be kept as it is")
	}
}
