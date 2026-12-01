import "settings.just"

mod admin '../app/admin/web/justfile'
mod blog '../app/blog/web/justfile'
mod iam '../app/iam/web/justfile'

install: admin::install

build: admin::build blog::build iam::build

lint: admin::lint blog::lint iam::lint

test: admin::test blog::test iam::test
