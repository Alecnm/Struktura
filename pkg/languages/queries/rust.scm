; ADT definitions

(struct_item
    name: (type_identifier) @name.definition.class) @definition.class

(enum_item
    name: (type_identifier) @name.definition.class) @definition.class

(union_item
    name: (type_identifier) @name.definition.class) @definition.class

; type aliases

(type_item
    name: (type_identifier) @name.definition.class) @definition.class

; function definitions

(source_file
    (function_item
        name: (identifier) @name.definition.function) @definition.function)

; trait definitions and methods

(trait_item
    name: (type_identifier) @name.definition.interface) @definition.interface

(trait_item
    name: (type_identifier) @type.definition.owner
    body: (declaration_list
        (function_signature_item
            name: (identifier) @name.definition.method) @definition.method))

; impl methods

(impl_item
    type: (type_identifier) @method.receiver
    body: (declaration_list
        (function_item
            name: (identifier) @name.definition.method) @definition.method))

; module definitions
(mod_item
    name: (identifier) @name.definition.module) @definition.module

; macro definitions

(macro_definition
    name: (identifier) @name.definition.macro) @definition.macro

; imports

(use_declaration
    argument: (scoped_identifier
        path: (scoped_identifier) @import.module
        name: (identifier) @import.symbol)) @import.spec

(use_declaration
    argument: (use_as_clause
        path: (scoped_identifier
            path: (scoped_identifier) @import.module
            name: (identifier) @import.symbol)
        alias: (identifier) @import.alias)) @import.spec

; references

(call_expression
    function: (scoped_identifier
        path: [(identifier) (scoped_identifier)] @reference.qualifier
        name: (identifier) @name.reference.call)) @reference.call

(call_expression
    function: (identifier) @name.reference.call) @reference.call

(call_expression
    function: (field_expression
        value: (identifier) @reference.qualifier
        field: (field_identifier) @name.reference.call)) @reference.call

(macro_invocation
    macro: (identifier) @name.reference.call) @reference.call

; implementations

(impl_item
    trait: (type_identifier) @name.reference.implementation) @reference.implementation

(impl_item
    type: (type_identifier) @name.reference.implementation
    !trait) @reference.implementation

; type bindings

(parameter
    pattern: (identifier) @type.binding.name
    type: (type_identifier) @type.binding.type) @type.binding

(parameter
    pattern: (identifier) @type.binding.name
    type: (reference_type
        type: (type_identifier) @type.binding.type)) @type.binding

(parameter
    pattern: (identifier) @type.binding.name
    type: (reference_type
        type: (abstract_type
            trait: (type_identifier) @type.binding.type))) @type.binding
