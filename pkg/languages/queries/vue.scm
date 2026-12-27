(function_signature
  name: (identifier) @name.definition.function) @definition.function

(method_signature
  name: (property_identifier) @name.definition.method) @definition.method

(abstract_method_signature
  name: (property_identifier) @name.definition.method) @definition.method

(abstract_class_declaration
  name: (type_identifier) @name.definition.class) @definition.class

(module
  name: (identifier) @name.definition.module) @definition.module

(interface_declaration
  name: (type_identifier) @name.definition.interface) @definition.interface

(type_annotation
  (type_identifier) @name.reference.type) @reference.type

(new_expression
  constructor: (identifier) @name.reference.class) @reference.class

(function_declaration
  name: (identifier) @name.definition.function) @definition.function

(method_definition
  name: (property_identifier) @name.definition.method) @definition.method

(class_declaration
  name: (type_identifier) @name.definition.class) @definition.class

(interface_declaration
  name: (type_identifier) @name.definition.class) @definition.class

(type_alias_declaration
  name: (type_identifier) @name.definition.type) @definition.type

(enum_declaration
  name: (identifier) @name.definition.enum) @definition.enum

(import_statement
  (import_clause (identifier) @import.alias)
  source: (string) @import.module) @import.spec

(import_statement
  (import_clause (namespace_import (identifier) @import.alias))
  source: (string) @import.module) @import.spec

(import_statement
  (import_clause (named_imports
    (import_specifier !alias name: (identifier) @import.symbol)))
  source: (string) @import.module) @import.spec

(import_statement
  (import_clause (named_imports
    (import_specifier name: (identifier) @import.symbol alias: (identifier) @import.alias)))
  source: (string) @import.module) @import.spec

(call_expression
  function: (identifier) @name.reference.call) @reference.call

(call_expression
  function: (member_expression
    object: (identifier) @reference.qualifier
    property: (property_identifier) @name.reference.call)
  arguments: (_) @reference.call)

(variable_declarator
  name: (identifier) @name.definition.variable) @definition.variable
