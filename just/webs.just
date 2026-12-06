import "settings.just"

mod admin '../app/admin/web/justfile'
mod blog '../app/blog/web/justfile'
mod console '../app/console/web/justfile'
mod identity '../app/identity/web/justfile'

install: admin::install

build: admin::build blog::build console::build identity::build

lint: admin::lint blog::lint console::lint identity::lint

test: admin::test blog::test console::test identity::test
