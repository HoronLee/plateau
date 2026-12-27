import "settings.just"

mod admin '../app/admin/web/justfile'
mod identity '../app/identity/web/justfile'

install: admin::install

build: admin::build identity::build

lint: admin::lint identity::lint

test: admin::test identity::test
