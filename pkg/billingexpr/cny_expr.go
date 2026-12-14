package billingexpr

import (
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
	"github.com/expr-lang/expr/vm"
	"github.com/shopspring/decimal"
)

// CNYExpression 保存已编译的人民币计费公式，可在预扣和结算时重复求值。
type CNYExpression struct {
	program   *vm.Program
	usedVars  map[string]bool
	taskUsage bool
	rules     []RequestRuleTrace
}

// UsedTokenVariables 返回用来归一化上游用量的变量集合。
func (pricing *CNYExpression) UsedTokenVariables() map[string]bool {
	return maps.Clone(pricing.usedVars)
}

// CompileCNYExpression 编译人民币公式，金额字面量和金额运算使用有理数。
func CompileCNYExpression(source string, taskUsage bool) (*CNYExpression, error) {
	legacy, err := compileEntryFromCacheByHash(source, ExprHashString(source))
	if err != nil {
		return nil, err
	}
	if taskUsage && legacy.fixedPricing {
		return nil, fmt.Errorf("fixed pricing is not supported for CNY task usage expressions")
	}
	_, body := ParseExprVersion(source)
	tree, err := parser.Parse(body)
	if err != nil {
		return nil, err
	}
	rewrite := cnyExpressionRewrite{source: []rune(body)}
	rewritten, err := rewrite.arithmetic(tree.Node)
	if err != nil {
		return nil, err
	}
	env := maps.Clone(getCompileEnv(legacy.version))
	maps.Copy(env, cnyExpressionEnv(&TraceResult{}))
	program, err := expr.Compile(rewritten, expr.Env(env), expr.Optimize(false))
	if err != nil {
		return nil, err
	}
	return &CNYExpression{program: program, usedVars: legacy.usedVars, taskUsage: taskUsage, rules: rewrite.rules}, nil
}

// Settle 用准确的人民币金额结算，折扣和分组倍率同样参与精确运算。
func (pricing *CNYExpression) Settle(params TokenParams, request RequestInput, groupRatio decimal.Decimal) (CNYAmount, TraceResult, error) {
	trace := TraceResult{BillingUnit: BillingUnitToken, RequestRules: slices.Clone(pricing.rules)}
	env, err := billingProgramEnv(pricing.usedVars, params, request, &trace)
	if err != nil {
		return 0, trace, err
	}
	maps.Copy(env, cnyExpressionEnv(&trace))
	value, err := expr.Run(pricing.program, env)
	if err != nil {
		return 0, trace, err
	}
	cost, ok := value.(*big.Rat)
	if !ok {
		return 0, trace, fmt.Errorf("invalid CNY result type %T", value)
	}
	amount, err := settleCNYRat(cost, groupRatio.Rat(), pricing.taskUsage)
	return amount, trace, err
}

type cnyExpressionRewrite struct {
	source []rune
	rules  []RequestRuleTrace
}

// arithmetic 替换金额分支的数学运算，条件仍按已有表达式规则判断。
func (rewrite *cnyExpressionRewrite) arithmetic(node ast.Node) (string, error) {
	switch n := node.(type) {
	case *ast.IntegerNode, *ast.FloatNode:
		location := node.Location()
		raw := strings.ReplaceAll(string(rewrite.source[location.From:location.To]), "_", "")
		if _, err := cnyNumber(raw); err != nil {
			return "", err
		}
		return "cnyNumber(" + strconv.Quote(raw) + ")", nil
	case *ast.IdentifierNode:
		return "cnyNumber(" + n.String() + ")", nil
	case *ast.UnaryNode:
		if n.Operator != "-" && n.Operator != "+" {
			break
		}
		child, err := rewrite.arithmetic(n.Node)
		if err != nil || n.Operator == "+" {
			return child, err
		}
		return `cnyOp("-", cnyNumber("0"), ` + child + ")", nil
	case *ast.BinaryNode:
		if !slices.Contains([]string{"+", "-", "*", "/"}, n.Operator) {
			break
		}
		left, err := rewrite.arithmetic(n.Left)
		if err != nil {
			return "", err
		}
		right, err := rewrite.arithmetic(n.Right)
		if err != nil {
			return "", err
		}
		return "cnyOp(" + strconv.Quote(n.Operator) + ", " + left + ", " + right + ")", nil
	case *ast.ConditionalNode:
		if !n.Ternary {
			break
		}
		yes, err := rewrite.arithmetic(n.Exp1)
		if err != nil {
			return "", err
		}
		no, err := rewrite.arithmetic(n.Exp2)
		if err != nil {
			return "", err
		}
		multiplier, numeric := requestRuleNumber(n.Exp1)
		fallback, fallbackNumeric := requestRuleNumber(n.Exp2)
		if numeric && fallbackNumeric && fallback == 1 && usesRequestProbe(n.Cond) {
			index := len(rewrite.rules)
			rewrite.rules = append(rewrite.rules, RequestRuleTrace{Cond: n.Cond.String(), Multiplier: multiplier})
			yes = "cnyMatched(" + strconv.Itoa(index) + ", " + yes + ")"
		}
		return "(" + n.Cond.String() + " ? " + yes + " : " + no + ")", nil
	case *ast.CallNode:
		switch n.Callee.String() {
		case "tier":
			value, err := rewrite.arithmetic(n.Arguments[1])
			return "cnyTier(" + n.Arguments[0].String() + ", " + value + ")", err
		case "fixed":
			value, err := rewrite.arithmetic(n.Arguments[0])
			return "cnyFixed(" + value + ")", err
		case "u", "param":
			return "cnyNumber(" + n.String() + ")", nil
		}
	}
	return "", fmt.Errorf("unsupported CNY amount expression: %s", node.String())
}

// cnyNumber 将原始价格或运行时用量转换为有理数，拒绝异常数值。
func cnyNumber(value any) (*big.Rat, error) {
	switch n := value.(type) {
	case int:
		return big.NewRat(int64(n), 1), nil
	case int64:
		return big.NewRat(n, 1), nil
	case float64:
		if !math.IsInf(n, 0) && !math.IsNaN(n) {
			return decimal.NewFromFloat(n).Rat(), nil
		}
	case string:
		d, err := decimal.NewFromString(n)
		if err == nil && d.Exponent() >= -100 && d.Exponent() <= 100 {
			return d.Rat(), nil
		}
	}
	return nil, fmt.Errorf("invalid numeric CNY value")
}

// cnyExpressionEnv 提供精确的金额运算和档位记录。
func cnyExpressionEnv(trace *TraceResult) map[string]any {
	return map[string]any{
		"cnyNumber": cnyNumber,
		"cnyOp": func(op string, left, right *big.Rat) (*big.Rat, error) {
			result := new(big.Rat)
			switch op {
			case "+":
				result.Add(left, right)
			case "-":
				result.Sub(left, right)
			case "*":
				result.Mul(left, right)
			case "/":
				if right.Sign() == 0 {
					return nil, fmt.Errorf("division by zero in CNY expression")
				}
				result.Quo(left, right)
			default:
				return nil, fmt.Errorf("invalid CNY arithmetic operator")
			}
			if result.Num().BitLen() > 4096 || result.Denom().BitLen() > 4096 {
				return nil, fmt.Errorf("CNY intermediate value exceeds arithmetic limit")
			}
			return result, nil
		},
		"cnyTier": func(name string, amount *big.Rat) *big.Rat {
			trace.MatchedTier = name
			return amount
		},
		"cnyMatched": func(index int, amount *big.Rat) *big.Rat {
			trace.RequestRules[index].Matched = true
			return amount
		},
		"cnyFixed": func(amount *big.Rat) *big.Rat {
			trace.BillingUnit = BillingUnitRequest
			return new(big.Rat).Mul(amount, big.NewRat(1_000_000, 1))
		},
	}
}
