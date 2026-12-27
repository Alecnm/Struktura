; Definitions

(class_declaration
  "interface"
  (type_identifier) @name.definition.interface) @definition.interface

(class_declaration
  "interface"
  (type_identifier) @type.definition.owner
  (class_body
    (function_declaration
      (simple_identifier) @name.definition.method) @definition.method))

(class_declaration
  "class"
  (type_identifier) @name.definition.class) @definition.class

(class_declaration
  "class"
  (type_identifier) @method.receiver
  (class_body
    (function_declaration
      (simple_identifier) @name.definition.method) @definition.method))

(source_file
  (function_declaration
    (simple_identifier) @name.definition.function) @definition.function)

(object_declaration
  (type_identifier) @name.definition.object) @definition.object

; Imports

(import_header
  (identifier) @import.module
  (import_alias (type_identifier) @import.alias)) @import.spec

(import_header
  (identifier) @import.module .) @import.spec

; References

(call_expression
  [
    (simple_identifier) @name.reference.call
    (navigation_expression
      (simple_identifier) @reference.qualifier
      (navigation_suffix
        (simple_identifier) @name.reference.call))
  ]) @reference.call

(delegation_specifier
  [
    (user_type) @name.reference.type
    (constructor_invocation
      (user_type) @name.reference.type)
  ]) @reference.type

; Type bindings

(parameter
  (simple_identifier) @type.binding.name
  (user_type (type_identifier) @type.binding.type)) @type.binding
