# Tested PHP packages

gophper runs popular packages from Packagist as native PHP does.
Each package's own test suite ran twice: with native PHP 8.5, and with gophper.
The table counts the tests that ended differently.
Tests that need a server or an account, such as those of Flysystem for S3, are left out.

> [!NOTE]
> A difference is a test that passes with native PHP and not with gophper.
> A test that fails with both is no difference.
> A test that native PHP skips for lack of an extension is none either. gophper has more extensions built in.

## Results

| Package | Version | Tests | Differences |
| --- | --- | --- | --- |
| [briannesbitt/Carbon](https://github.com/briannesbitt/Carbon) | 3.17.0 | 6,596 | 0 |
| [brick/math](https://github.com/brick/math) | 1.0.0 | 24,803 | 0 |
| [composer/semver](https://github.com/composer/semver) | 3.6.2 | 2,309 | 0 |
| [doctrine/dbal](https://github.com/doctrine/dbal) | 4.6.0 | 4,254 | 0 |
| [doctrine/inflector](https://github.com/doctrine/inflector) | 2.1.1 | 1,214 | 0 |
| [egulias/EmailValidator](https://github.com/egulias/EmailValidator) | 4.0.7 | 401 | 0 |
| [erusev/parsedown](https://github.com/erusev/parsedown) | 1.8.0 | 68 | 0 |
| [firebase/php-jwt](https://github.com/firebase/php-jwt) | v7.3.1 | 137 | 0 |
| [guzzle/guzzle](https://github.com/guzzle/guzzle) | 7.19.2 | 2,262 | 2 |
| [guzzle/psr7](https://github.com/guzzle/psr7) | 3.8.0 | 3,224 | 0 |
| [laravel/framework](https://github.com/laravel/framework) | v13.49.0 | 17,408 | 1 |
| [nikic/PHP-Parser](https://github.com/nikic/PHP-Parser) | v5.10.0 | 1,945 | 0 |
| [PHPOffice/PhpSpreadsheet](https://github.com/PHPOffice/PhpSpreadsheet) | 5.14.0 | 23,943 | 0 |
| [phpseclib/phpseclib](https://github.com/phpseclib/phpseclib) | 3.0.60 | 3,910 | 4 |
| [ramsey/uuid](https://github.com/ramsey/uuid) | 4.10.0 | 2,295 | 0 |
| [sebastianbergmann/phpunit](https://github.com/sebastianbergmann/phpunit) | 12.5.51 | 4,189 | 0 |
| [Seldaek/monolog](https://github.com/Seldaek/monolog) | 3.14.0 | 1,386 | 0 |
| [Symfony Console](https://github.com/symfony/symfony) | v8.2.2 | 2,643 | 0 |
| [Symfony HttpFoundation](https://github.com/symfony/symfony) | v8.2.2 | 2,613 | 1 |
| [Symfony Process](https://github.com/symfony/symfony) | v8.2.2 | 245 | 1 |
| [Symfony String](https://github.com/symfony/symfony) | v8.2.2 | 3,183 | 0 |
| [Symfony Yaml](https://github.com/symfony/symfony) | v8.2.2 | 1,811 | 0 |
| [thephpleague/commonmark](https://github.com/thephpleague/commonmark) | 2.12.1 | 7,217 | 0 |
| [thephpleague/csv](https://github.com/thephpleague/csv) | 9.31.1 | 1,659 | 0 |
| [thephpleague/flysystem](https://github.com/thephpleague/flysystem) | 3.36.0 | 690 | 0 |
| [twigphp/Twig](https://github.com/twigphp/Twig) | v3.32.1 | 3,130 | 2 |

That is 123,535 tests, with 11 differences.

## The differences

| Package | Tests | Reason |
| --- | --- | --- |
| Guzzle | 2 | They look for a CA bundle in php.ini or in a file of Linux's. gophper has Mozilla's bundle inside, so HTTPS works. |
| Laravel | 1 | It needs `pdo_odbc`, which gophper lacks |
| phpseclib | 4 | They ask libsodium for AES-GCM, which it has only for CPUs with AES instructions. phpseclib's other engines work. |
| Symfony HttpFoundation | 1 | It is skipped where `session.use_strict_mode` is on. That is the default since PHP 8.6. |
| Symfony Process | 1 | It prints `PATH`. gophper puts the directory of its own `php` first there. |
| Twig | 2 | They are skipped where Xdebug is loaded. gophper has it built in. |

## PHP's own tests

PHP comes with tests for the language and its extensions. gophper passes 20,315 of the 20,403 that ran, which is 99.6%.
[Small differences](php.md#small-differences) lists what the others are about.

## Run it yourself

The tool is in gophper's repository. It needs Go, git, native PHP and Composer.

```bash
go build -o gophper ./cmd/gophper
go run ./internal/packagist -gophper ./gophper -composer composer.phar monolog twig
```

Without a name it runs every package.
