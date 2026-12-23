import "settings.just"

mod admin '../app/admin/service/justfile'
mod audit '../app/audit/service/justfile'
mod blog '../app/blog/service/justfile'
mod cloudrun '../app/cloudrun/service/justfile'
mod devops '../app/devops/service/justfile'
mod identity '../app/identity/service/justfile'
mod resourcemanager '../app/resourcemanager/service/justfile'

REGISTRY_DIR := module_directory()
ROOT_DIR := clean(join(REGISTRY_DIR, ".."))
JUST := just_executable()

_gen: admin::_gen audit::_gen blog::_gen cloudrun::_gen devops::_gen identity::_gen resourcemanager::_gen
_build: admin::_build audit::_build blog::_build cloudrun::_build devops::_build identity::_build resourcemanager::_build
# Type-level generation includes shared root API once.
gen: _root-api _gen

[unix]
_root-api:
    @"{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" api

[windows]
_root-api:
    @& "{{ JUST }}" --justfile "{{ join(ROOT_DIR, "justfile") }}" api

build: gen _build

lint: admin::lint-go audit::lint-go blog::lint-go cloudrun::lint-go devops::lint-go identity::lint-go resourcemanager::lint-go

clean: admin::clean audit::clean blog::clean cloudrun::clean devops::clean identity::clean resourcemanager::clean

gen-conf: admin::gen-conf audit::gen-conf blog::gen-conf cloudrun::gen-conf devops::gen-conf identity::gen-conf resourcemanager::gen-conf
openapi: admin::openapi audit::openapi blog::openapi cloudrun::openapi devops::openapi identity::openapi resourcemanager::openapi
wire: admin::wire audit::wire blog::wire cloudrun::wire devops::wire identity::wire resourcemanager::wire
gen-ent: admin::gen-ent audit::gen-ent blog::gen-ent cloudrun::gen-ent devops::gen-ent identity::gen-ent resourcemanager::gen-ent
