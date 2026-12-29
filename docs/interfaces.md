# Interfaces and enums

## Interfaces

`Interface[T]` makes a PHP interface for a Go interface. Go and PHP classes can both implement it.

```go
type Shape interface {
	Area(ctx context.Context) (float64, error)
}

type Circle struct {
	R float64 `json:"r"`
}

func (c *Circle) Area(context.Context) (float64, error) { return math.Pi * c.R * c.R, nil }

// phpShape makes an object of PHP a Shape.
type phpShape struct{ o *gophper.Object }

func (s phpShape) Area(ctx context.Context) (float64, error) {
	v, err := s.o.Call(ctx, "area")
	if err != nil {
		return 0, err
	}
	area, _ := v.(float64) // PHP has checked the return type.
	return area, nil
}
```

```go
shape := ext.Interface[Shape]("Shape").Adapt(func(o *gophper.Object) Shape { return phpShape{o} })
shape.Method("area", Shape.Area)

circle := ext.Class[Circle]("Circle").Implements("Shape")
circle.Constructor(func(r float64) *Circle { return &Circle{r} }).Params("r")
circle.Method("area", (*Circle).Area)

ext.Func("total_area", func(ctx context.Context, shapes ...Shape) (sum float64, err error) {
	for _, s := range shapes {
		area, err := s.Area(ctx)
		if err != nil {
			return 0, err
		}
		sum += area
	}
	return sum, nil
}).Params("shapes")
```

```php
class Square implements Shape {
	public function __construct(private float $side) {}
	public function area(): float { return $this->side ** 2; }
}

printf("%.2f\n", total_area(new Circle(1), new Square(2)));
```

```
7.14
```

| Part | Role |
| --- | --- |
| `Method(name, Shape.Area)` | Declares the method in PHP |
| `Adapt(fn)` | Turns an object of a PHP class into a `Shape`. Without it, PHP classes cannot implement the interface. |
| `Extends(names...)`, `Const`, `Doc` | The rest of a PHP interface |

> [!IMPORTANT]
> What `Adapt` returns must hold the `*gophper.Object` it got, and be comparable.
> gophper keeps one such value for each object. Returned to PHP, it is the original object again.

An object of a Go class skips `Adapt`. Go gets its `*Circle`.

## Enums

`Enum[T]` makes a backed enum for a named string or integer type.

```go
type Suit string

const (
	Hearts Suit = "H"
	Spades Suit = "S"
)

func (s Suit) Color() string {
	if s == Hearts {
		return "red"
	}
	return "black"
}
```

```go
suit := ext.Enum[Suit]("Suit").Case("Hearts", Hearts).Case("Spades", Spades)
suit.Method("color", Suit.Color)
ext.Func("opposite", func(s Suit) Suit {
	if s == Hearts {
		return Spades
	}
	return Hearts
}).Params("s = Suit::Hearts")
```

```php
echo Suit::Hearts->color(), "\n";
var_dump(opposite(), opposite(Suit::from("S")));
```

```
red
enum(Suit::Spades)
enum(Suit::Hearts)
```

A Go function that returns a value with no case throws a `ValueError`.
An enum also has `Static`, `Const`, `Implements` and `Doc`.
