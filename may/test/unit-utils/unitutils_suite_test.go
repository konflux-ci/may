package unitutils_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestUnitUtils(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Unit Utils Suite")
}
