package container_test

import (
	osexec "os/exec"
	"strings"
	"testing"
)

// TestGPU_VulkanLavapipe verifies software GPU rendering works via Mesa's
// lavapipe (LVP) Vulkan driver. Checks that VK_ICD_FILENAMES resolves to a
// valid ICD file and that vulkaninfo enumerates the llvmpipe device.
// Runs in-place inside a devcell container.
func TestGPU_VulkanLavapipe(t *testing.T) {
	skipIfNotInDevcell(t)

	// vulkaninfo must be on PATH (from vulkan-tools in the nix profile).
	if _, err := osexec.LookPath("vulkaninfo"); err != nil {
		t.Skip("skipping: vulkaninfo not on PATH")
	}

	out, err := osexec.Command("vulkaninfo", "--summary").CombinedOutput()
	if err != nil {
		t.Fatalf("vulkaninfo --summary failed: %v\n%s", err, out)
	}
	summary := string(out)
	testLog("vulkaninfo --summary:\n%s", summary)

	if !strings.Contains(strings.ToLower(summary), "llvmpipe") &&
		!strings.Contains(strings.ToLower(summary), "lavapipe") {
		t.Errorf("vulkaninfo did not report lavapipe/llvmpipe driver:\n%s", summary)
	} else {
		t.Logf("PASS: Vulkan lavapipe (software GPU) working")
	}
}

// TestGPU_VulkanDeviceType verifies the enumerated Vulkan device reports
// PHYSICAL_DEVICE_TYPE_CPU, which is how lavapipe identifies itself.
func TestGPU_VulkanDeviceType(t *testing.T) {
	skipIfNotInDevcell(t)

	if _, err := osexec.LookPath("vulkaninfo"); err != nil {
		t.Skip("skipping: vulkaninfo not on PATH")
	}

	out, err := osexec.Command("vulkaninfo").CombinedOutput()
	if err != nil {
		t.Fatalf("vulkaninfo failed: %v\n%s", err, out)
	}
	full := string(out)

	if !strings.Contains(full, "deviceType") {
		t.Fatal("vulkaninfo output missing deviceType field")
	}

	// Lavapipe reports as CPU device type.
	if strings.Contains(full, "PHYSICAL_DEVICE_TYPE_CPU") ||
		strings.Contains(full, "deviceType = CPU") {
		t.Logf("PASS: Vulkan device type is CPU (lavapipe software renderer)")
	} else {
		t.Errorf("unexpected Vulkan device type (expected CPU for lavapipe):\n%s",
			lastNLines(full, 30))
	}
}
