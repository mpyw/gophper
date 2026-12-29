//declscope:namespace main

package main

// suite is the test suite of one package.
type suite struct {
	name string
	// repo is the package's repository on GitHub, and tag the release to test.
	repo, tag string
	// phpunit is the command in the repository. Empty is vendor/bin/phpunit.
	phpunit string
	args    []string
}

// suites has the packages to compare. A tag stays until someone raises it, so
// that a difference comes from gophper and not from a new release.
var suites = []suite{
	{name: "brick-math", repo: "brick/math", tag: "1.0.0"},
	{name: "carbon", repo: "briannesbitt/Carbon", tag: "3.17.0"},
	{name: "commonmark", repo: "thephpleague/commonmark", tag: "2.12.1"},
	{name: "csv", repo: "thephpleague/csv", tag: "9.31.1"},
	{name: "dbal", repo: "doctrine/dbal", tag: "4.6.0"},
	{name: "email-validator", repo: "egulias/EmailValidator", tag: "4.0.7"},
	{name: "flysystem", repo: "thephpleague/flysystem", tag: "3.36.0"},
	{name: "guzzle", repo: "guzzle/guzzle", tag: "7.19.2"},
	{name: "inflector", repo: "doctrine/inflector", tag: "2.1.1"},
	{name: "laravel", repo: "laravel/framework", tag: "v13.49.0"},
	{name: "monolog", repo: "Seldaek/monolog", tag: "3.14.0"},
	{name: "parsedown", repo: "erusev/parsedown", tag: "1.8.0"},
	{name: "php-jwt", repo: "firebase/php-jwt", tag: "v7.3.1"},
	{name: "php-parser", repo: "nikic/PHP-Parser", tag: "v5.10.0"},
	{name: "phpseclib", repo: "phpseclib/phpseclib", tag: "3.0.60",
		args: []string{"-c", "tests/phpunit.xml", "--testsuite", "phpseclib Unit Test Suite", "--order-by", "default"}},
	{name: "phpspreadsheet", repo: "PHPOffice/PhpSpreadsheet", tag: "5.14.0"},
	{name: "phpunit", repo: "sebastianbergmann/phpunit", tag: "12.5.51", phpunit: "phpunit", args: []string{"--testsuite", "unit"}},
	{name: "psr7", repo: "guzzle/psr7", tag: "3.8.0"},
	{name: "semver", repo: "composer/semver", tag: "3.6.2", phpunit: "vendor/bin/simple-phpunit"},
	{name: "symfony-console", repo: "symfony/symfony", tag: "v8.2.2", phpunit: "phpunit", args: []string{"src/Symfony/Component/Console"}},
	{name: "symfony-http-foundation", repo: "symfony/symfony", tag: "v8.2.2", phpunit: "phpunit", args: []string{"src/Symfony/Component/HttpFoundation"}},
	{name: "symfony-process", repo: "symfony/symfony", tag: "v8.2.2", phpunit: "phpunit", args: []string{"src/Symfony/Component/Process"}},
	{name: "symfony-string", repo: "symfony/symfony", tag: "v8.2.2", phpunit: "phpunit", args: []string{"src/Symfony/Component/String"}},
	{name: "symfony-yaml", repo: "symfony/symfony", tag: "v8.2.2", phpunit: "phpunit", args: []string{"src/Symfony/Component/Yaml"}},
	{name: "twig", repo: "twigphp/Twig", tag: "v3.32.1", phpunit: "vendor/bin/simple-phpunit"},
	{name: "uuid", repo: "ramsey/uuid", tag: "4.10.0"},
}
