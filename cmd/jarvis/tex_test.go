package main

import "testing"

// The formulas of real answers, as a terminal shows them.
func TestTex(t *testing.T) {
	for src, want := range map[string]string{
		`\frac{\partial f}{\partial x}`:                    "∂f/∂x",
		`F = \frac{dp}{dt} = m\frac{dv}{dt} = ma`:          "F = dp/dt = m dv/dt = ma",
		`x=x_0+v_0t+\frac12at^2`:                           "x = x₀ + v₀t + 1/2 at²",
		`\lim_{h \to 0} \frac{f(x+h, y_0) - f(x, y_0)}{h}`: "lim(h → 0) (f(x + h, y₀) − f(x, y₀))/h",
		`\nabla f = \left(\frac{\partial f}{\partial x}, \frac{\partial f}{\partial y}\right)`: "∇f = (∂f/∂x, ∂f/∂y)",
		`f(x,y) = \frac{xy}{x^2+y^2}`:                              "f(x, y) = xy/(x² + y²)",
		`\mathbb{R}^n \to \mathbb{R}^m`:                            "ℝⁿ → ℝᵐ",
		`\sum_{i=1}^{n} i^2`:                                       "∑ᵢ₌₁ⁿ i²",
		`\sqrt{x^2+1} \neq \sqrt[3]{x}`:                            "√(x² + 1) ≠ ³√x",
		`y = \text{constante}`:                                     "y = constante",
		`\vec{v} \cdot \hat{n} \geq 0`:                             "v⃗ · n̂ ≥ 0",
		`E = mc^{2}, \quad \Delta x \Delta p \geq \frac{\hbar}{2}`: "E = mc², ΔxΔp ≥ ℏ/2",
		`e^{i\pi} + 1 = 0`:                                         "e^(iπ) + 1 = 0",
		`a^{\alpha}`:                                               "a^α",
		"g'(x) = \\lim_{h\\to0} A \\\\\n= B":                       "g'(x) = lim(h → 0) A\n= B",
		`\unknown{x}`:                                              "unknownx",
	} {
		if got := tex(src); got != want {
			t.Errorf("tex(%q)\n got %q\nwant %q", src, got, want)
		}
	}
}

// Prices and lone dollar signs are not formulas.
func TestUntex(t *testing.T) {
	for src, want := range map[string]string{
		`a derivada $\frac{\partial f}{\partial x}$ mede`: "a derivada ∂f/∂x mede",
		"$$\nV = IR\n$$":      "V = IR",
		`custa R$ 90 e US$ 5`: "custa R$ 90 e US$ 5",
		`de $5 a $10`:         "de $5 a $10",
		`\(x^2\) e \[y_1\]`:   "x² e y₁",
	} {
		if got := untex(src); got != want {
			t.Errorf("untex(%q) = %q, want %q", src, got, want)
		}
	}
}
