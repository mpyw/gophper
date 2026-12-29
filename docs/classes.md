# Classes

`Class[T]` makes a PHP class for a Go struct. The objects are values of `*T`, and stay in Go.

```go
type Account struct {
	Owner   string `json:"owner"`
	Note    string `json:"note"`
	balance int
}

func NewAccount(owner string, balance int) (*Account, error) {
	if balance < 0 {
		return nil, gophper.Throw("ValueError", "the balance is negative")
	}
	return &Account{Owner: owner, balance: balance}, nil
}

func (a *Account) Deposit(amount int) { a.balance += amount }
func (a *Account) Balance() int       { return a.balance }

type SavingsAccount struct {
	Account
	Rate float64 `json:"rate"`
}

func NewSavingsAccount(owner string, rate float64) *SavingsAccount {
	return &SavingsAccount{Account{Owner: owner}, rate}
}
```

```go
account := ext.Class[Account]("Account").
	Fields("owner").        // read-only
	WritableFields("note"). // read and write
	Const("CURRENCY", "JPY").
	Open() // PHP and Go classes may extend it
account.Constructor(NewAccount).Params("owner", "balance = 0")
account.Method("deposit", (*Account).Deposit).Params("amount")
account.Property("balance", (*Account).Balance)

savings := ext.Class[SavingsAccount]("SavingsAccount").Extends("Account").Fields("rate")
savings.Constructor(NewSavingsAccount).Params("owner", "rate")
```

The class then looks like this in PHP:

```php
class Account
{
    const string CURRENCY = 'JPY';

    final public string $owner { get {} }

    final public string $note { get {} set {} }

    final public int $balance { get {} }

    public function __construct(string $owner, int $balance = 0) {}

    public function deposit(int $amount): void {}
}

final class SavingsAccount extends \Account
{
    final public float $rate { get {} }

    public function __construct(string $owner, float $rate) {}
}
```

```php
$a = new Account("Ann", 100);
$a->deposit(50);
$a->note = "VIP";
echo "$a->owner has $a->balance ", Account::CURRENCY, " ($a->note)\n";

$s = new SavingsAccount("Bob", 0.5);
$s->deposit(10);
echo total([$a, $s]), "\n";
var_dump($s instanceof Account);

try {
	$a->balance = 1000000;
} catch (Error $e) {
	echo $e->getMessage(), "\n";
}
```

```
Ann has 150 JPY (VIP)
160
bool(true)
Cannot write to get-only virtual property Account::$balance
```

## Members

| Call | What it defines |
| --- | --- |
| `Constructor(fn)` | `new`. `fn` returns `*T` or `(*T, error)`. Without it, only Go makes objects. |
| `Method(name, fn)` | A method. `fn` is a method expression, such as `(*Account).Deposit`, or a function that takes `*T` first. |
| `Static(name, fn)` | A static method |
| `Fields(names...)` | Read-only properties, from the struct's fields. The names are the [keys](types.md#arrays-and-structs). |
| `WritableFields(names...)` | The same, and PHP may write them |
| `Property(name, get)` | A property from a method. `Set(fn)` makes it writable, and `Type` and `Doc` describe it. |
| `Const(name, value)` | A class constant |
| `Doc(text)` | A doc comment |

> [!NOTE]
> `Method` accepts `__toString` and `__invoke`. No other name may start with `__`.

## Inheritance

| Wanted | How |
| --- | --- |
| A Go class extends a Go class | `Extends("Account")`. The Go struct embeds the parent, as `SavingsAccount` does. |
| A PHP class extends a Go class | `Open()` on the Go class. It is `final` otherwise. |
| A class implements an interface | `Implements("Countable")`, with every method defined |
| A class is an exception | `Extends("RuntimeException")`. `*T` must be an `error`. See [Errors and exceptions](errors.md). |

A Go function that takes `*Account` also accepts a `SavingsAccount`. It gets the embedded `Account`.

> [!WARNING]
> Go has no virtual methods. If a PHP subclass overrides a method, a call from Go still runs the Go method.
> Use an [interface](interfaces.md) where PHP should provide the behavior.

## Clone and serialize

PHP can neither clone nor serialize an object of a Go class, unless you say how.

```go
type Money struct {
	Amount   int    `json:"amount"`
	Currency string `json:"currency"`
}

func (m *Money) String() string { return fmt.Sprintf("%d %s", m.Amount, m.Currency) }
```

```go
money := ext.Class[Money]("Money").Fields("amount", "currency").Implements("Stringable")
money.Constructor(func(amount int, currency string) *Money { return &Money{amount, currency} }).
	Params("amount", "currency = 'JPY'")
money.Method("__toString", (*Money).String)
money.Clone(func(m *Money) (*Money, error) {
	c := *m
	return &c, nil
})
money.Serialize(
	func(m *Money) ([]string, error) { return []string{strconv.Itoa(m.Amount), m.Currency}, nil },
	func(s []string) (*Money, error) {
		if len(s) != 2 {
			return nil, errors.New("bad data")
		}
		amount, err := strconv.Atoi(s[0])
		return &Money{amount, s[1]}, err
	},
)
```

```php
$m = new Money(500);
$copy = clone $m;
$back = unserialize(serialize($m));
echo "$m, $copy, $back\n";
var_dump($m === $copy);
```

```
500 JPY, 500 JPY, 500 JPY
bool(false)
```

`Serialize` takes two functions. The first returns any value that PHP can hold, and the second turns it back.
PHP cannot clone exceptions, so `Clone` on an exception class is a mistake that `Err` reports.

## Cleanup

`OnRelease` runs when PHP lets go of an object.

```go
type TempFile struct{ f *os.File }

func (t *TempFile) Write(s string) error {
	_, err := t.f.WriteString(s)
	return err
}
```

```go
file := ext.Class[TempFile]("TempFile")
file.Constructor(func() (*TempFile, error) {
	f, err := os.CreateTemp("", "app-*")
	return &TempFile{f}, err
})
file.Method("write", (*TempFile).Write).Params("s")
file.OnRelease(func(t *TempFile) {
	_ = t.f.Close()
	_ = os.Remove(t.f.Name())
	_, _ = fmt.Println("removed")
})
```

```php
$t = new TempFile;
$t->write("data");
unset($t);
echo "after\n";
```

```
removed
after
```

| Topic | Behavior |
| --- | --- |
| When | Once PHP has no reference left, and at the end of the request at the latest. A fatal error does not prevent it. |
| How often | Once for each PHP object |
| During a Go function | It waits until the outermost Go function has returned. It does not run for a value that this function returns. |
| Calling PHP in it | Fails with `ErrNotInCall` |

> [!CAUTION]
> Do not close a value that requests share, such as a `*sql.DB`.
> Each request makes a PHP object of its own for it, so `OnRelease` runs in each.

## Identity

While PHP holds an object, the same Go pointer is the same PHP object. `===` is true for it.
`==` is true only for the same object too.
