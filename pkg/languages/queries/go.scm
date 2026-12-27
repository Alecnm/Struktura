(
  (comment)* @doc
  .
  (function_declaration
    name: (identifier) @name.definition.function) @definition.function
  (#strip! @doc "^//\\s*")
  (#set-adjacent! @doc @definition.function)
)

(
  (comment)* @doc
  .
  (method_declaration
    receiver: (parameter_list
      (parameter_declaration type: (_) @method.receiver))
    name: (field_identifier) @name.definition.method) @definition.method
  (#strip! @doc "^//\\s*")
  (#set-adjacent! @doc @definition.method)
)

(type_spec
  name: (type_identifier) @type.definition.owner
  type: (interface_type
    (method_elem
      name: (field_identifier) @name.definition.method) @definition.method))

(import_spec
  !name
  path: (interpreted_string_literal) @import.module) @import.spec

(import_spec
  name: (package_identifier) @import.alias
  path: (interpreted_string_literal) @import.module) @import.spec

(call_expression
  function: [
    (identifier) @name.reference.call
    (parenthesized_expression (identifier) @name.reference.call)
    (selector_expression
      operand: (identifier) @reference.qualifier
      field: (field_identifier) @name.reference.call)
    (parenthesized_expression
      (selector_expression
        operand: (identifier) @reference.qualifier
        field: (field_identifier) @name.reference.call))
  ]) @reference.call

(type_spec
  name: (type_identifier) @name.definition.type) @definition.type

(source_file
  (const_declaration
    (const_spec
      name: (identifier) @name.definition.constant) @definition.constant))

(source_file
  (var_declaration
    (var_spec
      name: (identifier) @name.definition.variable) @definition.variable))

(parameter_declaration
  name: (identifier) @type.binding.name
  type: (_) @type.binding.type) @type.binding

(var_spec
  name: (identifier) @type.binding.name
  type: (_) @type.binding.type) @type.binding

(type_identifier) @name.reference.type @reference.type
