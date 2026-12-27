pub trait Storer {
    fn save(&self);
    fn load(&self);
}
