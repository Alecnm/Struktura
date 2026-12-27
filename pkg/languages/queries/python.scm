(class_definition
  name: (identifier) @name.definition.class) @definition.class

(function_definition
  name: (identifier) @name.definition.function) @definition.function

(import_from_statement
  module_name: (dotted_name) @import.module
  name: (dotted_name) @import.symbol) @import.spec

(import_from_statement
  module_name: (dotted_name) @import.module
  name: (aliased_import
    name: (dotted_name) @import.symbol
    alias: (identifier) @import.alias)) @import.spec

(import_statement
  name: (dotted_name) @import.module) @import.spec

(import_statement
  name: (aliased_import
    name: (dotted_name) @import.module
    alias: (identifier) @import.alias)) @import.spec

(call
  function: [
      (identifier) @name.reference.call
      (attribute
        object: (identifier) @reference.qualifier
        attribute: (identifier) @name.reference.call)
  ]) @reference.call
