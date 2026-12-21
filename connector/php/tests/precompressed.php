<?php
/**
 * The .gz copies after a core update (connector/SPEC.md 2.14), on a real tree.
 *
 *   php connector/php/tests/precompressed.php
 *
 * SPDX-License-Identifier: GPL-2.0-or-later
 */

use CloudGround\Connector\Precompressed;

$root = sys_get_temp_dir() . '/cg-gz-' . bin2hex(random_bytes(6));
define('ABSPATH', $root . '/');
require __DIR__ . '/wp.php';
require __DIR__ . '/check.php';
require dirname(__DIR__) . '/cloudground-connector.php';

$put = function (string $rel, string $data, int $age = 0) use ($root): void {
    @mkdir(dirname("$root/$rel"), 0755, true);
    file_put_contents("$root/$rel", $data);
    touch("$root/$rel", time() - $age);
};
$old = str_repeat("a{color:red}\n", 200);
$new = str_repeat("b{color:blue}\n", 200);
$put('wp-includes/css/bar.css', $new);
$put('wp-includes/css/bar.css.gz', gzencode($old), 3600);
$put('wp-admin/css/menu.css', $new);
$put('wp-admin/css/menu.css.gz', gzencode($old), 3600);
$put('wp-admin/noise.js', random_bytes(2000));
$put('wp-admin/noise.js.gz', gzencode($old), 3600);
$put('wp-admin/current.css', $old, 7200);
$put('wp-admin/current.css.gz', 'current', 3600);
$put('wp-admin/lone.gz', 'lone', 3600);
$put('wp-content/plugins/p/p.css', $new);
$put('wp-content/plugins/p/p.css.gz', 'plugin', 3600);
$gz = fn (string $rel) => is_file("$root/$rel.gz") ? file_get_contents("$root/$rel.gz") : null;

section('events');
do_action('upgrader_process_complete', null, ['action' => 'update', 'type' => 'plugin']);
do_action('upgrader_process_complete', null);
check('a plugin update leaves core alone', $gz('wp-includes/css/bar.css'), gzencode($old));

section('core update');
do_action('upgrader_process_complete', null, ['action' => 'update', 'type' => 'core']);
check('stale copies go at once', [$gz('wp-includes/css/bar.css'), $gz('wp-admin/css/menu.css'), $gz('wp-admin/noise.js')], [null, null, null]);
check('a current copy stays', $gz('wp-admin/current.css'), 'current');
check('a .gz with no file stays', file_get_contents("$root/wp-admin/lone.gz"), 'lone');
check('wp-content is not touched', $gz('wp-content/plugins/p/p.css'), 'plugin');
do_action('shutdown');
check('the copies hold the new files', [gzdecode((string) $gz('wp-includes/css/bar.css')), gzdecode((string) $gz('wp-admin/css/menu.css'))], [$new, $new]);
check('readable by nginx', fileperms("$root/wp-admin/css/menu.css.gz") & 0777, 0644);
check('none for a file that does not compress', $gz('wp-admin/noise.js'), null);
check('no temporary file is left', glob("$root/wp-admin/{,css/}.cg-tmp-*", GLOB_BRACE), []);

$tree = new RecursiveIteratorIterator(new RecursiveDirectoryIterator($root, FilesystemIterator::SKIP_DOTS), RecursiveIteratorIterator::CHILD_FIRST);
foreach ($tree as $f) {
    $f->isDir() ? rmdir($f->getPathname()) : unlink($f->getPathname());
}
rmdir($root);
done();
