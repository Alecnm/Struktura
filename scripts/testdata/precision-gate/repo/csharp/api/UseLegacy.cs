using LegacyTarget = legacy.Target;

namespace api {
    public class UseLegacy {
        public void Handle() {
            LegacyTarget.Run();
        }
    }
}
