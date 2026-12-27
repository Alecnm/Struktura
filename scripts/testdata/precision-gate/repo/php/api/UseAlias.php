<?php
namespace Api;

use Legacy\Target as LegacyTarget;

class UseAlias {
    public function handle(): void {
        LegacyTarget::Run();
    }
}
