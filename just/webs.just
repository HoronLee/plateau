import "settings.just"

mod admin '../app/admin/web/justfile'
mod blog '../app/blog/web/justfile'
mod identity '../app/identity/web/justfile'

install: admin::install

build: admin::build blog::build identity::build

lint: admin::lint blog::lint identity::lint

test: admin::test blog::test identity::test
